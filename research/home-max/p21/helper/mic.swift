// Optional native macOS microphone tone-energy helper.
// Usage: ./mic <output.csv>   (stdin "Q" or EOF stops and flushes)
// Requests microphone authorization; exits on denial/failure. Never writes raw audio.

import Foundation
import AVFoundation
import Darwin
import Dispatch

struct Row {
    let hostNs: UInt64
    let e900: Float
    let e1300: Float
    let e2000: Float
    let e1600: Float
    let e2300: Float

    static let zero = Row(hostNs: 0, e900: 0, e1300: 0, e2000: 0, e1600: 0, e2300: 0)
}

func fail(_ message: String) -> Never {
    FileHandle.standardError.write(Data("mic: \(message)\n".utf8))
    exit(1)
}

func machTicksToNanos(_ ticks: UInt64, _ timebase: mach_timebase_info_data_t) -> UInt64? {
    let numer = UInt64(timebase.numer)
    let denom = UInt64(timebase.denom)
    guard numer > 0, denom > 0 else { return nil }
    let (whole, rem) = ticks.quotientAndRemainder(dividingBy: denom)
    let (wholeHi, wholeLo) = whole.multipliedFullWidth(by: numer)
    let (remHi, remLo) = rem.multipliedFullWidth(by: numer)
    guard wholeHi == 0, remHi == 0 else { return nil }
    let (result, overflow) = wholeLo.addingReportingOverflow(remLo / denom)
    return overflow ? nil : result
}

final class AuthResult {
    var granted = false
}

func ensureMicrophoneAccess() -> Bool {
    switch AVCaptureDevice.authorizationStatus(for: .audio) {
    case .authorized:
        return true
    case .notDetermined:
        let sem = DispatchSemaphore(value: 0)
        let box = AuthResult()
        AVCaptureDevice.requestAccess(for: .audio) { granted in
            box.granted = granted
            sem.signal()
        }
        sem.wait()
        return box.granted
    case .denied, .restricted:
        return false
    @unknown default:
        return false
    }
}

final class StopState {
    let semaphore = DispatchSemaphore(value: 0)
    private let lock = NSLock()
    private var stopped = false
    private var error: String?

    var isStopped: Bool {
        lock.lock()
        defer { lock.unlock() }
        return stopped
    }

    var errorMessage: String? {
        lock.lock()
        defer { lock.unlock() }
        return error
    }

    func requestStop(error message: String? = nil) {
        lock.lock()
        if stopped {
            if error == nil, let message = message {
                error = message
            }
            lock.unlock()
            return
        }
        stopped = true
        error = message
        lock.unlock()
        semaphore.signal()
    }
}

final class RowQueue {
    private let condition = NSCondition()
    private let capacity: Int
    private var storage: [Row]
    private var head = 0
    private var count = 0
    private var closed = false

    init(capacity: Int) {
        let cap = max(1, capacity)
        self.capacity = cap
        self.storage = Array(repeating: Row.zero, count: cap)
    }

    func push(_ row: Row) {
        condition.lock()
        if closed {
            condition.unlock()
            return
        }
        if count == capacity {
            head = (head + 1) % capacity // bounded: overwrite oldest row
            count -= 1
        }
        storage[(head + count) % capacity] = row
        count += 1
        condition.signal()
        condition.unlock()
    }

    func popBatch(_ limit: Int) -> [Row] {
        condition.lock()
        while count == 0 && !closed {
            condition.wait()
        }
        let n = min(limit, count)
        if n == 0 {
            condition.unlock()
            return []
        }
        var rows: [Row] = []
        rows.reserveCapacity(n)
        for _ in 0..<n {
            rows.append(storage[head])
            head = (head + 1) % capacity
            count -= 1
        }
        condition.unlock()
        return rows
    }

    func close() {
        condition.lock()
        closed = true
        condition.broadcast()
        condition.unlock()
    }

    var isClosed: Bool {
        condition.lock()
        defer { condition.unlock() }
        return closed
    }
}

func writerLoop(handle: FileHandle, queue: RowQueue, stopState: StopState) {
    defer {
        try? handle.synchronize()
        try? handle.close()
    }
    while true {
        let rows = queue.popBatch(256)
        if rows.isEmpty {
            if queue.isClosed { return }
            continue
        }
        var chunk = ""
        chunk.reserveCapacity(rows.count * 64)
        for r in rows {
            chunk += "\(r.hostNs),\(r.e900),\(r.e1300),\(r.e2000),\(r.e1600),\(r.e2300)\n"
        }
        do {
            try handle.write(contentsOf: Data(chunk.utf8))
        } catch {
            stopState.requestStop(error: "CSV write failed: \(error.localizedDescription)")
            return
        }
    }
}

func stdinLoop(stopState: StopState) {
    var buf = [UInt8](repeating: 0, count: 256)
    while true {
        let n = buf.withUnsafeMutableBytes { raw in
            read(STDIN_FILENO, raw.baseAddress!, raw.count)
        }
        if n > 0 {
            for i in 0..<n where buf[i] == 0x51 || buf[i] == 0x71 { // Q or q
                stopState.requestStop()
                return
            }
        } else if n == 0 {
            stopState.requestStop()
            return
        } else {
            if errno == EINTR { continue }
            let code = errno
            stopState.requestStop(error: "stdin read failed: \(String(cString: strerror(code)))")
            return
        }
    }
}

struct ToneKernel {
    let cosTable: [Float]
    let sinTable: [Float]
}

final class TapProcessor {
    private let sampleRate: Double
    private let winLen: Int
    private let hopLen: Int
    private let kernels: [ToneKernel]
    private let norm: Float
    private let timebase: mach_timebase_info_data_t
    private let queue: RowQueue
    private let stopState: StopState

    private var pending: [Float] = []
    private var pendingHostNs: UInt64 = 0
    private var anchored = false
    private var aborted = false

    init(sampleRate: Double, winLen: Int, hopLen: Int,
         timebase: mach_timebase_info_data_t, queue: RowQueue, stopState: StopState) {
        self.sampleRate = sampleRate
        self.winLen = winLen
        self.hopLen = hopLen
        self.timebase = timebase
        self.queue = queue
        self.stopState = stopState

        let frequencies: [Double] = [900, 1300, 2000, 1600, 2300]
        var built: [ToneKernel] = []
        built.reserveCapacity(frequencies.count)
        for f in frequencies {
            var cosTable = [Float](repeating: 0, count: winLen)
            var sinTable = [Float](repeating: 0, count: winLen)
            let omega = 2.0 * Double.pi * f / sampleRate
            for n in 0..<winLen {
                let phase = omega * Double(n)
                cosTable[n] = Float(cos(phase))
                sinTable[n] = Float(sin(phase))
            }
            built.append(ToneKernel(cosTable: cosTable, sinTable: sinTable))
        }
        self.kernels = built
        self.norm = Float(4.0 / (Double(winLen) * Double(winLen)))
        self.pending.reserveCapacity(winLen + 4096)
    }

    func handle(buffer: AVAudioPCMBuffer, when: AVAudioTime) {
        if aborted || stopState.isStopped { return }
        guard when.isHostTimeValid, when.hostTime != 0,
              let startNs = machTicksToNanos(when.hostTime, timebase) else {
            abort("invalid audio host timestamp")
            return
        }
        let frames = Int(buffer.frameLength)
        if frames == 0 { return }
        let bf = buffer.format
        guard bf.commonFormat == .pcmFormatFloat32, bf.channelCount > 0,
              bf.sampleRate == sampleRate, let channels = buffer.floatChannelData else {
            abort("invalid audio buffer format or sample rate: \(bf.sampleRate)")
            return
        }

        if !anchored {
            pendingHostNs = startNs
            anchored = true
        } else if !pending.isEmpty {
            let expected = pendingHostNs &+ sampleDurationNs(pending.count)
            let delta = startNs >= expected ? startNs - expected : expected - startNs
            if delta > 2_000_000 { 
                pending.removeAll(keepingCapacity: true)
                pendingHostNs = startNs
            } else {
                pendingHostNs = startNs - sampleDurationNs(pending.count)
            }
        } else {
            pendingHostNs = startNs
        }

        pending.reserveCapacity(pending.count + frames)
        let source = channels[0]
        let stride = bf.isInterleaved ? Int(bf.channelCount) : 1
        for i in 0..<frames {
            let x = source[i * stride]
            pending.append(x.isFinite ? x : 0)
        }

        while pending.count >= winLen {
            emitWindow()
            pending.removeFirst(hopLen)
            pendingHostNs &+= sampleDurationNs(hopLen)
        }
    }

    private func abort(_ message: String) {
        aborted = true
        stopState.requestStop(error: message)
    }

    private func emitWindow() {
        pending.withUnsafeBufferPointer { p in
            guard let base = p.baseAddress else { return }
            let e0 = self.toneEnergy(base, self.kernels[0], self.winLen)
            let e1 = self.toneEnergy(base, self.kernels[1], self.winLen)
            let e2 = self.toneEnergy(base, self.kernels[2], self.winLen)
            let e3 = self.toneEnergy(base, self.kernels[3], self.winLen)
            let e4 = self.toneEnergy(base, self.kernels[4], self.winLen)
            self.queue.push(Row(hostNs: self.pendingHostNs, e900: e0, e1300: e1,
                                e2000: e2, e1600: e3, e2300: e4))
        }
    }

    private func toneEnergy(_ samples: UnsafePointer<Float>, _ kernel: ToneKernel, _ count: Int) -> Float {
        var re: Float = 0
        var im: Float = 0
        kernel.cosTable.withUnsafeBufferPointer { c in
            kernel.sinTable.withUnsafeBufferPointer { s in
                for i in 0..<count {
                    let x = samples[i]
                    re += x * c[i]
                    im += x * s[i]
                }
            }
        }
        return (re * re + im * im) * self.norm
    }

    private func sampleDurationNs(_ sampleCount: Int) -> UInt64 {
        let ns = (Double(sampleCount) * 1_000_000_000.0 / sampleRate).rounded()
        return ns > 0 ? UInt64(ns) : 0
    }
}

@main
enum MicCLI {
    static func main() {
        guard CommandLine.arguments.count == 2, !CommandLine.arguments[1].isEmpty else {
            fail("usage: mic <output.csv>")
        }
        let outputPath = CommandLine.arguments[1]

        guard ensureMicrophoneAccess() else {
            fail("microphone authorization denied or unavailable")
        }

        var timebase = mach_timebase_info_data_t()
        guard mach_timebase_info(&timebase) == KERN_SUCCESS, timebase.numer != 0, timebase.denom != 0 else {
            fail("failed to query mach timebase")
        }

        let engine = AVAudioEngine()
        let input = engine.inputNode
        let format = input.outputFormat(forBus: 0)
        let sampleRate = format.sampleRate
        guard sampleRate.isFinite, sampleRate >= 8000.0, sampleRate <= 384000.0 else {
            fail("invalid input sample rate: \(sampleRate)")
        }
        guard format.channelCount > 0, format.commonFormat == .pcmFormatFloat32 else {
            fail("unsupported input format: native Float32 audio required")
        }

        let winLen = max(1, Int((sampleRate * 0.010).rounded())) // ~10 ms
        let hopLen = max(1, Int((sampleRate * 0.002).rounded())) // ~2 ms
        guard winLen > hopLen else {
            fail("invalid analysis window for sample rate: \(sampleRate)")
        }

        let stopState = StopState()
        let queue = RowQueue(capacity: 4096)
        let processor = TapProcessor(sampleRate: sampleRate, winLen: winLen, hopLen: hopLen,
                                     timebase: timebase, queue: queue, stopState: stopState)

        if !FileManager.default.fileExists(atPath: outputPath) {
            guard FileManager.default.createFile(atPath: outputPath, contents: nil, attributes: nil) else {
                fail("cannot create output CSV: \(outputPath)")
            }
        }
        guard let handle = FileHandle(forWritingAtPath: outputPath) else {
            fail("cannot open output CSV: \(outputPath)")
        }
        do {
            try handle.truncate(atOffset: 0)
            try handle.write(contentsOf: Data("host_ns,h900,h1300,h2000,h1600,h2300\n".utf8))
        } catch {
            try? handle.close()
            fail("cannot initialize output CSV: \(error.localizedDescription)")
        }

        input.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, when in
            processor.handle(buffer: buffer, when: when)
        }
        engine.prepare()
        do {
            try engine.start()
        } catch {
            engine.stop()
            input.removeTap(onBus: 0)
            try? handle.close()
            fail("failed to start audio engine: \(error.localizedDescription)")
        }

        let writerDone = DispatchSemaphore(value: 0)
        DispatchQueue.global(qos: .utility).async {
            writerLoop(handle: handle, queue: queue, stopState: stopState)
            writerDone.signal()
        }

        print("READY")
        fflush(stdout)

        Thread.detachNewThread {
            stdinLoop(stopState: stopState)
        }

        stopState.semaphore.wait()

        engine.stop()
        input.removeTap(onBus: 0)
        queue.close()
        writerDone.wait()

        if let error = stopState.errorMessage {
            fail(error)
        }
        exit(0)
    }
}
