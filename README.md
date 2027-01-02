# Cast Streaming Probe (HomeMaxProbe) · v0.2.0-rc4

[Download latest pre-release](https://github.com/aizaimosaou/cast-streaming-probe/releases). Software loopback verified; acoustic analyzer (`Analyze.html` v2) calibrated on a physical speaker (Phicomm R1) in a real room.

Experimental audio-only Cast Streaming sender for checking a speaker you own. In default tone mode, the probe asks for a target playout delay and records what the receiver reports over RTCP. In `-clicks` mode, it pairs local PC reference clicks (1300 Hz) with Cast speaker clicks (2000 Hz) across 400 ms and 100 ms rounds so a single phone recording can be analyzed locally in `Analyze.html` to check whether the speaker tracks the requested 300 ms change (`Δ ≈ 300 ms`).

This is an independent pure-Go implementation with zero third-party Go modules (`CGO_ENABLED=0`). Prebuilt standalone binaries are provided for Windows x64, Linux x64, and macOS (arm64 / x64). It uses neither a browser nor a Web Audio receiver. Review the source and build it yourself if you prefer.

## Home Max measurements (December 2026 – January 2027)

[P32-G–P35-B · Home Max interruptions and recovery](https://github.com/aizaimosaou/cast-streaming-probe/tree/08c29ce365e456d0d4f346766810c9a76097512e/research/home-max/p32g-p35b) · Relative acoustic measurements, event traces and software controls with offline replay.

[P35-C field data and P35-D timing analysis](https://github.com/aizaimosaou/cast-streaming-probe/tree/2ae2ee9ae36533bd1136239c731027d2a7eed32a/research/home-max/p35c) · Delayed originals, retries and relative acoustic changes on one Home Max. [Recording archives and replay](https://github.com/aizaimosaou/cast-streaming-probe/releases/tag/home-max-data-p35c).

[P28–P32-F: timing data and offline replay](https://github.com/aizaimosaou/cast-streaming-probe/tree/732b86d83e46a8cc8752ea4bdff6109eb3170d84/research/home-max/p28-p32f) · Single-speaker measurements, queue-depth experiments and simulated recovery. Absolute sub-60 ms playback remains unverified.

[P22–P27-R1 research and reproducible data](https://github.com/aizaimosaou/cast-streaming-probe/blob/6345e4fa351ba092b0322b380ce4670d349b16af/research/home-max/RESULTS.md) · P22 and P24–P26 measurements, P27 simulations and [P27-R1 Home Max hardware data and source](https://github.com/aizaimosaou/cast-streaming-probe/tree/6345e4fa351ba092b0322b380ce4670d349b16af/research/home-max/p27-r1) with pre-encoded audio.

### Earlier P19–P21 results

Two Google Home Max speakers were tested individually using native audio-only Cast Streaming and pre-encoded Opus. Playback timing followed changes in the requested delay down to 20 ms. **At a 20 ms target, the estimated acoustic delays were 88.56 ms and 85.49 ms** in the two speakers' initial P21 runs with 20 ms frames.

Across 14 single-speaker segments, we subtracted the requested delay from each segment's median acoustic estimate. The median difference was **66.22 ms**. The Mac reference output and microphone distances were not independently calibrated. The cause of the difference is still open, and live Windows capture-to-speaker latency remains unmeasured.

[Research code, methods and sanitized logs](https://github.com/aizaimosaou/cast-streaming-probe/tree/research/home-max-p19-p21/research/home-max) · [P21 measurements by segment](https://github.com/aizaimosaou/cast-streaming-probe/blob/research/home-max-p19-p21/research/home-max/p21/data/segments.csv)

**What experiment would distinguish a sender or reference timing error from buffering inside the receiver?** We welcome code reviews and independent measurements in [Discussion #7410](https://github.com/music-assistant/support/discussions/7410#discussioncomment-20562048).

The experimental tools are on the research branch. The instructions below cover the rc4 probe on `main`.

## Relative acoustic timing check (`-clicks` + `Analyze.html`)

Use this mode to verify whether a Cast speaker tracks a 300 ms target change (400 ms → 100 ms) in a real room:

1. **Setup**: Put the PC and speaker on the same LAN (avoid double NAT / weak Wi-Fi). Route PC audio to **built-in or wired speakers** (not Bluetooth, HDMI, or Cast). Lower both volumes.
2. **Record**: Place a phone midway between the PC speaker and the Cast speaker. Start a single recording (WAV 44.1/48 kHz recommended; disable voice enhancement/AGC if possible).
3. **Run**:
   - **Windows**: Double-click `Start.cmd` (or run `.\HomeMaxProbe.exe -clicks -ip 192.168.1.50 -evidence clicks.txt`).
   - **Linux / macOS**: Run `./start.sh` (or `./HomeMaxProbe -clicks -ip 192.168.1.50 -evidence clicks.txt`). Local reference playback automatically uses `afplay` on macOS or `paplay` / `pw-play` / `aplay` on Linux.
4. **Analyze locally**: Stop recording after both rounds finish (~28 s), open `Analyze.html` in Edge/Chrome, and select the audio file. Nothing is uploaded.
   - `Analyze.html` v2 uses **first-arrival onset detection** (rejecting room reflections and mic-bump spikes) and supports both unified **1300 Hz × 2** (default in rc4, eliminating PC speaker/DSP frequency group-delay bias) and legacy **800 → 1300 Hz** recordings.
   - A `Δ` near `300 ms` with `5/5 pairs` and low `MAD` supports tracking of the requested delay change. This measures relative delta only, not absolute latency.

## Which path should I use?

- **Speaker owners** can start with the Windows steps below. Double-click for the guided check. Any command-line argument selects non-interactive mode.
- **Developers** can build this same program from source and compare [no SR, initial SR and periodic SR](docs/measurement.md). See [observations and seven reports](examples/results.md), [clock mapping](docs/clock-synchronization.md), [protocol and fixture](docs/protocol.md) and [OwnTone integration notes](docs/owntone-integration.md).

On an Open Screen software receiver at 100 ms, the initial SR alone was enough to complete a 12-second run. With SRs off, the receiver logged packet drops before the first SR.

## First run

1. Put the PC and speaker on the same trusted LAN. Use an idle, ungrouped speaker. **Lower its volume before starting.** The probe launches a Cast app, which can interrupt playback. It sends no volume or firmware changes.
2. Extract the Windows release into a writable folder. Double-click `HomeMaxProbe.exe`, enter the speaker's private IPv4 address and press Enter. A blank input cancels.
3. Listen for a steady 10-second tone over about 12 seconds at the 400 ms baseline. Note dropouts, stutter or silence. No microphone is needed. Choose what you actually heard. A successful session can still be silent.

The tool accepts private IPv4 or loopback addresses, uses TCP 8009 by default and sends UDP to the negotiated port on that same IP. It does not discover devices, contact a telemetry service or upload reports. The receiver itself may use its normal online services. Keep the report local until reviewed.

## Guided test (no arguments)

Invalid addresses prompt again. A blank address cancels. The initial test requests 400 ms. If it completes and you do not report silence, you can continue at 200, 100, 60, 50, 40, 20 and 100 ms. Each step starts a new session. Allow about two minutes plus time to answer. The final 100 ms repeats an earlier setting. Connection, authentication and launch failures stop the sequence. Later negotiation or media failures can be recorded while the remaining targets continue.

Press Ctrl+C once to end early and let the program save collected results. Closing the window abruptly can lose them. Speaker model and firmware are optional. Leave them blank if unsure. Do not enter a personal device name, address or serial number.

The wizard saves one probe-report-YYYYMMDD-HHMMSS.txt in the current working directory. The summary separates protocol results from listening observations. The lowest clear target is the smallest request with protocol success and a clear listening response. It does not measure acoustic latency. A later round timeout during negotiation or media allows the next step, including the final recovery run. Setup timeouts stop the wizard. Review the diagnostics before sharing. You can attach the reviewed text file or paste just the summary in a [device test issue](https://github.com/aizaimosaou/cast-streaming-probe/issues/new?template=device-test.yml) after the template is published. Issues are public. Nothing is submitted automatically.

## PowerShell

Replace the example IP. Use a new report name each time. Without `-evidence`, output goes to the console only.

```powershell
.\HomeMaxProbe.exe -ip 192.168.1.50 -delay 400 -evidence baseline.evidence
.\HomeMaxProbe.exe -ip 192.168.1.50 -matrix -evidence matrix.evidence
.\HomeMaxProbe.exe -ip 192.168.1.50 -delay 40 -request-adaptive-ext -evidence adaptive40.evidence
```

Run the matrix only after the baseline succeeds. It launches separate sessions at 400, 200, 100, 60, 50, 40, 20 and 100 ms, stopping at the first failure. Allow about two minutes. The last command requests the optional adaptive extension for comparison with the unmodified 40 ms offer. It does not change the target during playback.

On Linux or macOS, run the same flags with `./HomeMaxProbe` instead of `.\HomeMaxProbe.exe`.

## Reading results

- `result ok` means the sender completed the protocol check and received heartbeat replies. Check `send_complete`, `media_rtcp` and whether you actually heard the tone.
- `delay_min_ms` and `delay_max_ms` are receiver checkpoint reports. RTT is a network statistic. Retransmissions are not a loss rate. Neither an ANSWER nor matching RTCP feedback proves a particular acoustic delay.
- An absent extension in an ANSWER cannot identify the device's internal policy. A failure at `device_auth`, CONNECT or LAUNCH is not proof that a delay was rejected. There is no fallback to the video app.
- Exit codes are 0 for success, 1 for a failed session or timeout, and 2 for invalid arguments or an unavailable output file. The overall limit is 30 seconds per session. A failed matrix can contain earlier successful runs.

If sharing results, include OS, CPU architecture, firmware version, whether playback was audible and any dropouts. Review the wizard report or CLI .evidence file before sharing. It omits the target IP, session IDs, certificates and encryption keys. Do not share full terminal captures or private keys.

## Interpreting CLI diagnostics

A failure keeps the legacy result line and adds a diagnostic reason. Unknown device messages are sanitized. The media summary includes first_feedback_ms from media start, max_feedback_gap_ms between consecutive valid checkpoints, and delay_changes. Missing timing values use -1. The first 16 changes are listed as elapsed-ms:checkpoint-frame:previous-ms:new-ms. Unacknowledged frames and retransmissions are not measurements of packet loss. Historical example reports come from v0.1.0.

## Build from source

The source archive includes all Go source files, unit tests, both public trust anchors and the encoded sine wave. No third-party Go modules are required.

On Linux or macOS (Go 1.22+):

```sh
CGO_ENABLED=0 go test ./...
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -buildvcs=false -trimpath -ldflags="-s -w" -o HomeMaxProbe .
```

On Windows (PowerShell, Go 1.22+):

```powershell
$env:CGO_ENABLED = "0"
$env:GOOS = "windows"
$env:GOARCH = "amd64"
go test ./...
go vet ./...
go build -buildvcs=false -trimpath -ldflags="-s -w" -o HomeMaxProbe.exe .
Get-FileHash .\HomeMaxProbe.exe -Algorithm SHA256
```

The Windows candidate was cross-compiled with Go 1.27.5 on Linux amd64. For a byte comparison use that toolchain and an unchanged source archive without Git metadata. SHA-256 checks detect mismatches, not publisher identity.

## Implementation and limits

Cast app `85CDB22F`, one stereo Opus stream at 48 kHz, 20 ms frames, 960 RTP ticks per frame. By default the sender transmits an initial RTCP Sender Report before the first Opus frame and periodic Sender Reports every 500 ms so the receiver can map NTP-to-RTP timestamps, and parses Cast RTCP feedback (`CAST` / `CST2`) to log the receiver's reported `playout_delay`. The embedded file holds 600 raw packets, each prefixed with its little-endian 16-bit length. It was made offline using libopus and contains a 10-second 440 Hz sine with 1 second of silence at each end. No microphone, audio capture or speaker pairing is involved.

Cast uses a temporary TLS certificate. The probe uses Cast DeviceAuth instead of ordinary web hostname verification. Before CONNECT it requests SHA-256 in the challenge and verifies the certificate chain, nonce, validity and RSASSA-PKCS1-v1.5 signature (SHA-256 or legacy SHA-1, matching Open Screen's default policy) binding the nonce and TLS leaf. This experimental implementation does not check Cast revocation lists or implement all Open Screen compatibility paths. Use only on a trusted network. The optional `-dev-root` replaces production roots with a supplied public PEM for a controlled software receiver. Never use that option for a real speaker or load a root supplied by a stranger.

Protocol reference and embedded public roots: [Open Screen dd57df50](https://chromium.googlesource.com/openscreen/+/dd57df508f463f65df35ee297564707969e1e789/cast/common/certificate/) (cast_root_ca_cert_der-inc.h and eureka_root_ca_der-inc.h). See LICENSE.OpenScreen and LICENSE.Go for third-party notices. This project is not affiliated with Google.

The probe has been tested with an Open Screen software receiver and physical Home Max speakers. Results may vary across firmware versions.



## Licensing and provenance

Original contributions are available under the [MIT License](LICENSE). Keep [Go](LICENSE.Go) and [Open Screen](LICENSE.OpenScreen) notices with distributions. The public roots retain their upstream terms. No OwnTone code or libopus executable is bundled. The implementation and documentation were developed with AI assistance. Review before integrating.
