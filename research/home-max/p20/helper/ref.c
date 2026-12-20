/*
 * p20 reference helper: DefaultOutput AudioUnit, 48 kHz / stereo Float32,
 * non-interleaved client format. Latency values are reported for diagnostics
 * only and are never added to playback targets or event timestamps.
 */
#define _DARWIN_C_SOURCE

#include <AudioToolbox/AudioToolbox.h>
#include <AudioUnit/AudioUnit.h>
#include <CoreAudio/CoreAudio.h>
#include <CoreFoundation/CoreFoundation.h>
#include <mach/mach.h>
#include <mach/mach_time.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <errno.h>
#include <math.h>

#define CA_ELEM_MAIN ((AudioObjectPropertyElement)0)

#define SAMPLE_RATE            48000
#define PULSE_AMPLITUDE        0.18
#define PULSE_RING_CAP         256u
#define EVENT_RING_CAP         2048u
#define MAX_ACTIVE             16
#define MIN_LEAD_NS            1000000ULL       /* 1 ms scheduling guard */
#define MAX_DURATION_MS        60000LL

static const double kPi = 3.14159265358979323846264338327950288;

enum { EV_EVENT = 1, EV_ERROR = 2 };
enum {
    EC_NONE = 0,
    EC_HOST_INVALID = 1,
    EC_HOST_BACKWARD = 2,
    EC_PAST_DUE = 3,
    EC_ABORTED = 4,
    EC_ACTIVE_FULL = 5,
    EC_NO_IO = 6
};
enum { STOP_RUNNING = 0, STOP_TRANSITION = 1, STOP_READY = 2 };
enum { REASON_NONE = 0, REASON_NORMAL = 1, REASON_ERROR = 2 };

typedef struct {
    uint64_t target_host_ns;
    int32_t id;
    int32_t freq_hz;
    int32_t dur_ms;
    int32_t nframes;
} Pulse;

typedef struct {
    uint64_t t_cb_now_ns;
    uint64_t buffer_host_ns;
    int64_t offset_samples;
    int32_t id;
    int32_t type;
    int32_t host_valid;
    int32_t code;
} Event;

typedef struct {
    int32_t active;
    int32_t id;
    int32_t freq_hz;
    int32_t nframes;
    int32_t pos;
    uint32_t start_offset;
} ActivePulse;

/* SPSC pulse queue: stdin thread -> render callback. */
static Pulse g_pulse_ring[PULSE_RING_CAP];
static _Atomic uint32_t g_pulse_head = 0;
static _Atomic uint32_t g_pulse_tail = 0;

/* SPSC event queue: render callback -> stdout event thread. */
static Event g_evt_ring[EVENT_RING_CAP];
static _Atomic uint32_t g_evt_head = 0;
static _Atomic uint32_t g_evt_tail = 0;
static atomic_int g_event_overflow = 0;

/* Callback-owned state. */
static ActivePulse g_active[MAX_ACTIVE];
static atomic_int cancel_pending;
static int g_cb_faulted = 0;
static int g_cb_have_prev = 0;
static uint64_t g_cb_prev_host_ticks = 0;
static _Atomic uint64_t g_rendered_until_ns = 0;

/* Process/thread coordination (non-RT). */
static atomic_int g_stop = STOP_RUNNING;
static int g_stop_reason = REASON_NONE;
static atomic_int g_au_stopped = 0;
static pthread_mutex_t g_out_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_t g_event_tid;
static mach_timebase_info_data_t g_tb;

/* Device snapshot for route/sample-rate monitoring. */
static AudioDeviceID g_device_id = kAudioObjectUnknown;
static int g_have_nominal = 0;
static int g_have_actual = 0;
static Float64 g_initial_nominal_rate = 0.0;
static Float64 g_initial_actual_rate = 0.0;

static uint64_t ticks_to_ns(uint64_t ticks)
{
    return (uint64_t)(((__uint128_t)ticks * (__uint128_t)g_tb.numer) /
                      (__uint128_t)g_tb.denom);
}

static void sleep_ms(unsigned ms)
{
    uint64_t ns = (uint64_t)ms * 1000000ULL;
    uint64_t ticks = (uint64_t)(((__uint128_t)ns * (__uint128_t)g_tb.denom +
                                 (__uint128_t)(g_tb.numer - 1u)) /
                                (__uint128_t)g_tb.numer);
    (void)mach_wait_until(mach_absolute_time() + ticks);
}

static void emit_line(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
static void emit_line(const char *fmt, ...)
{
    char buf[2048];
    va_list ap;
    int n;
    size_t len;

    va_start(ap, fmt);
    n = vsnprintf(buf, sizeof(buf), fmt, ap);
    va_end(ap);
    if (n < 0) return;
    len = (size_t)n;
    if (len > sizeof(buf) - 2u) len = sizeof(buf) - 2u;
    buf[len++] = '\n';
    buf[len] = '\0';

    pthread_mutex_lock(&g_out_mu);
    (void)fputs(buf, stdout);
    (void)fflush(stdout);
    pthread_mutex_unlock(&g_out_mu);
}

static void stop_normal(void)
{
    int expected = STOP_RUNNING;
    if (atomic_compare_exchange_strong(&g_stop, &expected, STOP_TRANSITION)) {
        g_stop_reason = REASON_NORMAL;
        atomic_store_explicit(&g_stop, STOP_READY, memory_order_release);
    }
}

static void stop_error(const char *fmt, ...) __attribute__((format(printf, 1, 2)));
static void stop_error(const char *fmt, ...)
{
    int expected = STOP_RUNNING;
    if (atomic_compare_exchange_strong(&g_stop, &expected, STOP_TRANSITION)) {
        char detail[1024];
        va_list ap;
        g_stop_reason = REASON_ERROR;
        va_start(ap, fmt);
        (void)vsnprintf(detail, sizeof(detail), fmt, ap);
        va_end(ap);
        emit_line("ERR %s", detail);
        atomic_store_explicit(&g_stop, STOP_READY, memory_order_release);
    }
}

static void wait_stop_ready(void)
{
    while (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_READY) {
        sleep_ms(1);
    }
}

/* ---------- SPSC rings ---------- */

static int pulse_push(const Pulse *p)
{
    uint32_t head = atomic_load_explicit(&g_pulse_head, memory_order_relaxed);
    uint32_t tail = atomic_load_explicit(&g_pulse_tail, memory_order_acquire);
    if ((uint32_t)(head - tail) >= PULSE_RING_CAP) return 0;
    g_pulse_ring[head & (PULSE_RING_CAP - 1u)] = *p;
    atomic_store_explicit(&g_pulse_head, head + 1u, memory_order_release);
    return 1;
}

static int event_push(const Event *e)
{
    uint32_t head = atomic_load_explicit(&g_evt_head, memory_order_relaxed);
    uint32_t tail = atomic_load_explicit(&g_evt_tail, memory_order_acquire);
    if ((uint32_t)(head - tail) >= EVENT_RING_CAP) {
        atomic_store(&g_event_overflow, 1);
        return 0;
    }
    g_evt_ring[head & (EVENT_RING_CAP - 1u)] = *e;
    atomic_store_explicit(&g_evt_head, head + 1u, memory_order_release);
    return 1;
}

static int event_pop(Event *out)
{
    uint32_t tail = atomic_load_explicit(&g_evt_tail, memory_order_relaxed);
    uint32_t head = atomic_load_explicit(&g_evt_head, memory_order_acquire);
    if (tail == head) return 0;
    *out = g_evt_ring[tail & (EVENT_RING_CAP - 1u)];
    atomic_store_explicit(&g_evt_tail, tail + 1u, memory_order_release);
    return 1;
}

static int event_empty(void)
{
    uint32_t tail = atomic_load_explicit(&g_evt_tail, memory_order_relaxed);
    uint32_t head = atomic_load_explicit(&g_evt_head, memory_order_acquire);
    return tail == head;
}

static void cb_push_event(int32_t type, int32_t id,
                          uint64_t t_cb_now_ns, uint64_t buffer_host_ns,
                          int64_t offset_samples, int32_t host_valid, int32_t code)
{
    Event e;
    e.t_cb_now_ns = t_cb_now_ns;
    e.buffer_host_ns = buffer_host_ns;
    e.offset_samples = offset_samples;
    e.id = id;
    e.type = type;
    e.host_valid = host_valid;
    e.code = code;
    (void)event_push(&e);
}

/* Called only from the render callback on a fatal path. */
static void cb_drain_queued(uint64_t now_ns, uint64_t buf_ns, int32_t code)
{
    for (;;) {
        uint32_t tail = atomic_load_explicit(&g_pulse_tail, memory_order_relaxed);
        uint32_t head = atomic_load_explicit(&g_pulse_head, memory_order_acquire);
        Pulse pc;
        if (tail == head) break;
        pc = g_pulse_ring[tail & (PULSE_RING_CAP - 1u)];
        atomic_store_explicit(&g_pulse_tail, tail + 1u, memory_order_release);
        cb_push_event(EV_EVENT, pc.id, now_ns, buf_ns, 0, 0, code);
    }
}

/* ---------- Render callback ---------- */

static uint64_t frames_to_ns(uint32_t frames)
{
    return (uint64_t)(((__uint128_t)frames * 1000000000ULL + 24000ULL) / 48000ULL);
}

/* Round a signed nanosecond delta to the nearest frame at 48 kHz. */
static int64_t ns_delta_to_frames(__int128 delta_ns)
{
    const __int128 ns_per_sec = 1000000000LL;
    if (delta_ns >= 0) {
        return (int64_t)((delta_ns * 48000 + ns_per_sec / 2) / ns_per_sec);
    }
    return -(int64_t)(((-delta_ns) * 48000 + ns_per_sec / 2) / ns_per_sec);
}

static void cb_zero_buffers(AudioBufferList *ioData)
{
    UInt32 b;
    if (!ioData) return;
    for (b = 0; b < ioData->mNumberBuffers; b++) {
        AudioBuffer *ab = &ioData->mBuffers[b];
        if (ab->mData && ab->mDataByteSize > 0) {
            memset(ab->mData, 0, (size_t)ab->mDataByteSize);
        }
    }
}

static void cb_add_sample(AudioBufferList *ioData, uint32_t frame, float sample)
{
    UInt32 b;
    for (b = 0; b < ioData->mNumberBuffers; b++) {
        AudioBuffer *ab = &ioData->mBuffers[b];
        UInt32 ch = ab->mNumberChannels;
        UInt32 bpf;
        UInt32 cap_frames;
        float *dst;
        UInt32 c;

        if (!ab->mData || ch == 0) continue;
        bpf = ch * (UInt32)sizeof(float);
        cap_frames = ab->mDataByteSize / bpf;
        if (frame >= cap_frames) continue;
        dst = (float *)ab->mData + (size_t)frame * (size_t)ch;
        for (c = 0; c < ch; c++) dst[c] += sample;
    }
}

static OSStatus render_cb(void *inRefCon, AudioUnitRenderActionFlags *ioActionFlags,
                          const AudioTimeStamp *inTimeStamp, UInt32 inBusNumber,
                          UInt32 inNumberFrames, AudioBufferList *ioData)
{
    uint64_t now_ns;
    uint64_t raw_ticks;
    uint64_t buf_ns;
    int host_valid;
    int slot;
    int a;

    (void)inRefCon;
    (void)ioActionFlags;
    (void)inBusNumber;

    /* Always silence the output first; real-time path has no IO/allocation/locks. */
    cb_zero_buffers(ioData);
    if (g_cb_faulted) return noErr;

    now_ns = ticks_to_ns(mach_absolute_time());

    if (!ioData || !inTimeStamp || inNumberFrames == 0) {
        g_cb_faulted = 1;
        cb_push_event(EV_ERROR, -1, now_ns, 0, 0, 0, EC_NO_IO);
        return noErr;
    }

    host_valid = (inTimeStamp->mFlags & kAudioTimeStampHostTimeValid) != 0;
    raw_ticks = inTimeStamp->mHostTime;
    if (!host_valid || raw_ticks == 0) {
        g_cb_faulted = 1;
        cb_push_event(EV_ERROR, -1, now_ns, 0, 0, 0, EC_HOST_INVALID);
        cb_drain_queued(now_ns, 0, EC_ABORTED);
        return noErr;
    }

    buf_ns = ticks_to_ns(raw_ticks);
    if (g_cb_have_prev && raw_ticks < g_cb_prev_host_ticks) {
        g_cb_faulted = 1;
        cb_push_event(EV_ERROR, -1, now_ns, buf_ns, 0, 1, EC_HOST_BACKWARD);
        cb_drain_queued(now_ns, buf_ns, EC_ABORTED);
        return noErr;
    }
    g_cb_have_prev = 1;
    g_cb_prev_host_ticks = raw_ticks;

    /* Publish the host-time end of the buffer being rendered for schedule validation. */
    atomic_store_explicit(&g_rendered_until_ns,
                          buf_ns + frames_to_ns(inNumberFrames),
                          memory_order_relaxed);

    if (atomic_load_explicit(&cancel_pending, memory_order_acquire)) {
        atomic_store_explicit(&g_pulse_tail, atomic_load_explicit(&g_pulse_head, memory_order_acquire), memory_order_release);
        memset(g_active, 0, sizeof(g_active));
        atomic_store_explicit(&cancel_pending, 0, memory_order_release);
    }

    /* Admit all queued pulses whose rounded start frame lies in this buffer. */
    for (;;) {
        uint32_t tail = atomic_load_explicit(&g_pulse_tail, memory_order_relaxed);
        uint32_t head = atomic_load_explicit(&g_pulse_head, memory_order_acquire);
        const Pulse *ps;
        Pulse pc;
        __int128 delta;
        int64_t off;

        if (tail == head) break;
        ps = &g_pulse_ring[tail & (PULSE_RING_CAP - 1u)];
        delta = (__int128)ps->target_host_ns - (__int128)buf_ns;
        off = ns_delta_to_frames(delta);
        if (off >= (int64_t)inNumberFrames) break;

        pc = *ps;
        atomic_store_explicit(&g_pulse_tail, tail + 1u, memory_order_release);

        if (off < 0) {
            cb_push_event(EV_EVENT, pc.id, now_ns, buf_ns, off, 0, EC_PAST_DUE);
            cb_drain_queued(now_ns, buf_ns, EC_ABORTED);
            g_cb_faulted = 1;
            return noErr;
        }

        slot = -1;
        for (a = 0; a < MAX_ACTIVE; a++) {
            if (!g_active[a].active) {
                slot = a;
                break;
            }
        }
        if (slot < 0) {
            cb_push_event(EV_EVENT, pc.id, now_ns, buf_ns, off, 0, EC_ACTIVE_FULL);
            cb_drain_queued(now_ns, buf_ns, EC_ABORTED);
            g_cb_faulted = 1;
            return noErr;
        }

        g_active[slot].active = 1;
        g_active[slot].id = pc.id;
        g_active[slot].freq_hz = pc.freq_hz;
        g_active[slot].nframes = pc.nframes;
        g_active[slot].pos = 0;
        g_active[slot].start_offset = (uint32_t)off;

        cb_push_event(EV_EVENT, pc.id, now_ns, buf_ns, off, 1, EC_NONE);
        if (atomic_load_explicit(&g_event_overflow, memory_order_relaxed)) {
            g_cb_faulted = 1;
            return noErr;
        }
    }

    /* Synthesize active pulses: Hann-windowed sine, amplitude 0.18, both channels. */
    for (a = 0; a < MAX_ACTIVE; a++) {
        ActivePulse *ap = &g_active[a];
        uint32_t j0;
        uint32_t avail;
        uint32_t rem;
        uint32_t count;
        uint32_t k;
        double inv_n;
        double w;

        if (!ap->active) continue;
        j0 = ap->start_offset;
        ap->start_offset = 0;
        if (j0 >= inNumberFrames) continue;

        avail = inNumberFrames - j0;
        rem = (uint32_t)(ap->nframes - ap->pos);
        count = avail < rem ? avail : rem;
        inv_n = 1.0 / (double)ap->nframes;
        w = 2.0 * kPi * (double)ap->freq_hz / (double)SAMPLE_RATE;

        for (k = 0; k < count; k++) {
            int32_t idx = ap->pos + (int32_t)k;
            double x = kPi * (double)idx;
            double env = sin(x * inv_n);
            float sample = (float)(PULSE_AMPLITUDE * env * env * sin(w * (double)idx));
            cb_add_sample(ioData, j0 + k, sample);
        }

        ap->pos += (int32_t)count;
        if (ap->pos >= ap->nframes) {
            ap->active = 0;
        }
    }

    return noErr;
}

/* ---------- Event thread ---------- */

static void handle_event(const Event *ev)
{
    if (ev->type == EV_EVENT) {
        emit_line("E %d %llu %llu %lld %d",
                  (int)ev->id,
                  (unsigned long long)ev->t_cb_now_ns,
                  (unsigned long long)ev->buffer_host_ns,
                  (long long)ev->offset_samples,
                  ev->host_valid ? 1 : 0);
        if (!ev->host_valid || ev->code != EC_NONE) {
            switch (ev->code) {
            case EC_PAST_DUE:
                stop_error("pulse_timestamp_missed id=%d offset_samples=%lld",
                           (int)ev->id, (long long)ev->offset_samples);
                break;
            case EC_ACTIVE_FULL:
                stop_error("pulse_active_overflow id=%d", (int)ev->id);
                break;
            case EC_ABORTED:
                stop_error("pulse_aborted id=%d", (int)ev->id);
                break;
            default:
                stop_error("pulse_error id=%d code=%d", (int)ev->id, (int)ev->code);
                break;
            }
        }
        return;
    }

    switch (ev->code) {
    case EC_HOST_INVALID:
        stop_error("invalid_host_timestamp t_cb_now_ns=%llu buffer_host_ns=%llu host_valid=0",
                   (unsigned long long)ev->t_cb_now_ns,
                   (unsigned long long)ev->buffer_host_ns);
        break;
    case EC_HOST_BACKWARD:
        stop_error("invalid_host_timestamp_backward t_cb_now_ns=%llu buffer_host_ns=%llu host_valid=1",
                   (unsigned long long)ev->t_cb_now_ns,
                   (unsigned long long)ev->buffer_host_ns);
        break;
    case EC_NO_IO:
        stop_error("invalid_callback_buffer t_cb_now_ns=%llu",
                   (unsigned long long)ev->t_cb_now_ns);
        break;
    default:
        stop_error("callback_error t_cb_now_ns=%llu code=%d",
                   (unsigned long long)ev->t_cb_now_ns, (int)ev->code);
        break;
    }
}

static void *event_thread(void *arg)
{
    (void)arg;
    for (;;) {
        int got = 0;
        Event ev;

        while (event_pop(&ev)) {
            got = 1;
            handle_event(&ev);
        }
        if (atomic_load(&g_event_overflow)) {
            stop_error("event_queue_overflow");
        }
        if (atomic_load_explicit(&g_au_stopped, memory_order_acquire) && event_empty()) {
            break;
        }
        if (!got) sleep_ms(1);
    }
    return NULL;
}

/* ---------- CoreAudio property helpers ---------- */

static int hal_get_u32(AudioObjectID obj, AudioObjectPropertySelector sel,
                       AudioObjectPropertyScope scope, UInt32 *out)
{
    AudioObjectPropertyAddress addr;
    UInt32 v = 0;
    UInt32 sz = (UInt32)sizeof(v);
    OSStatus st;

    addr.mSelector = sel;
    addr.mScope = scope;
    addr.mElement = CA_ELEM_MAIN;
    st = AudioObjectGetPropertyData(obj, &addr, 0, NULL, &sz, &v);
    if (st != noErr || sz != (UInt32)sizeof(v)) return 0;
    *out = v;
    return 1;
}

static int hal_get_f64(AudioObjectID obj, AudioObjectPropertySelector sel,
                       AudioObjectPropertyScope scope, Float64 *out)
{
    AudioObjectPropertyAddress addr;
    Float64 v = 0.0;
    UInt32 sz = (UInt32)sizeof(v);
    OSStatus st;

    addr.mSelector = sel;
    addr.mScope = scope;
    addr.mElement = CA_ELEM_MAIN;
    st = AudioObjectGetPropertyData(obj, &addr, 0, NULL, &sz, &v);
    if (st != noErr || sz != (UInt32)sizeof(v)) return 0;
    *out = v;
    return 1;
}

static int hal_get_dev_u32(AudioDeviceID dev, AudioObjectPropertySelector sel,
                           int prefer_global, UInt32 *out)
{
    if (prefer_global) {
        if (hal_get_u32(dev, sel, kAudioObjectPropertyScopeGlobal, out)) return 1;
        if (hal_get_u32(dev, sel, kAudioDevicePropertyScopeOutput, out)) return 1;
    } else {
        if (hal_get_u32(dev, sel, kAudioDevicePropertyScopeOutput, out)) return 1;
        if (hal_get_u32(dev, sel, kAudioObjectPropertyScopeGlobal, out)) return 1;
    }
    return 0;
}

static int hal_default_output_device(AudioDeviceID *dev)
{
    AudioObjectPropertyAddress addr;
    AudioDeviceID v = kAudioObjectUnknown;
    UInt32 sz = (UInt32)sizeof(v);
    OSStatus st;

    addr.mSelector = kAudioHardwarePropertyDefaultOutputDevice;
    addr.mScope = kAudioObjectPropertyScopeGlobal;
    addr.mElement = CA_ELEM_MAIN;
    st = AudioObjectGetPropertyData(kAudioObjectSystemObject, &addr, 0, NULL, &sz, &v);
    if (st != noErr || sz != (UInt32)sizeof(v) || v == kAudioObjectUnknown) {
        *dev = kAudioObjectUnknown;
        return 0;
    }
    *dev = v;
    return 1;
}

static int hal_output_stream_latency(AudioDeviceID dev, UInt32 *out)
{
    AudioObjectPropertyAddress addr;
    AudioStreamID *streams = NULL;
    UInt32 size = 0;
    UInt32 n = 0;
    UInt32 i;
    UInt32 best = 0;
    int found = 0;

    addr.mSelector = kAudioDevicePropertyStreams;
    addr.mScope = kAudioDevicePropertyScopeOutput;
    addr.mElement = CA_ELEM_MAIN;
    if (AudioObjectGetPropertyDataSize(dev, &addr, 0, NULL, &size) != noErr ||
        size < (UInt32)sizeof(AudioStreamID)) {
        return 0;
    }

    streams = (AudioStreamID *)malloc((size_t)size);
    if (!streams) return 0;
    if (AudioObjectGetPropertyData(dev, &addr, 0, NULL, &size, streams) != noErr) {
        free(streams);
        return 0;
    }
    n = size / (UInt32)sizeof(AudioStreamID);

    for (i = 0; i < n; i++) {
        UInt32 lat = 0;
        if (hal_get_u32(streams[i], kAudioStreamPropertyLatency,
                        kAudioObjectPropertyScopeGlobal, &lat) ||
            hal_get_u32(streams[i], kAudioStreamPropertyLatency,
                        kAudioDevicePropertyScopeOutput, &lat)) {
            if (!found || lat > best) best = lat;
            found = 1;
        }
    }
    free(streams);

    if (!found) return 0;
    *out = best;
    return 1;
}

/* ---------- Monitoring and stdin threads ---------- */

static void *monitor_thread(void *arg)
{
    (void)arg;
    for (;;) {
        AudioDeviceID cur = kAudioObjectUnknown;
        UInt32 alive = 1;
        Float64 nom = 0.0, act = 0.0;
        int ok_nom, ok_act;

        if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) break;
        sleep_ms(250);
        if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) break;

        if (!hal_default_output_device(&cur) || cur != g_device_id) {
            stop_error("route_changed default_output=changed_or_unavailable initial_device=%u current_device=%u",
                       (unsigned)g_device_id, (unsigned)cur);
            break;
        }

        if (hal_get_dev_u32(g_device_id, kAudioDevicePropertyDeviceIsAlive, 1, &alive) &&
            alive == 0) {
            stop_error("route_changed device_alive=0 initial_device=%u",
                       (unsigned)g_device_id);
            break;
        }

        ok_nom = hal_get_f64(g_device_id, kAudioDevicePropertyNominalSampleRate,
                             kAudioObjectPropertyScopeGlobal, &nom);
        ok_act = hal_get_f64(g_device_id, kAudioDevicePropertyActualSampleRate,
                             kAudioObjectPropertyScopeGlobal, &act);

        if (g_have_nominal) {
            if (!ok_nom) {
                stop_error("sample_rate_changed nominal=-1 initial=%.6f",
                           g_initial_nominal_rate);
                break;
            }
            if (fabs(nom - g_initial_nominal_rate) > 0.5) {
                stop_error("sample_rate_changed nominal=%.6f initial=%.6f",
                           nom, g_initial_nominal_rate);
                break;
            }
        }
        if (!g_have_nominal && g_have_actual) {
            if (!ok_act) {
                stop_error("sample_rate_changed actual=-1 initial=%.6f",
                           g_initial_actual_rate);
                break;
            }
            if (fabs(act - g_initial_actual_rate) > 0.01 * g_initial_actual_rate) {
                stop_error("sample_rate_changed actual=%.6f initial=%.6f",
                           act, g_initial_actual_rate);
                break;
            }
        }
        if (!g_have_nominal && !g_have_actual && !ok_nom && !ok_act) {
            stop_error("route_changed sample_rate=-1 initial=-1");
            break;
        }
    }
    return NULL;
}

static int split_tokens(char *s, char **tok, int max_tok)
{
    int n = 0;
    char *p = s;

    while (*p) {
        while (*p == ' ' || *p == '\t' || *p == '\r' || *p == '\n') p++;
        if (!*p) break;
        if (n >= max_tok) return -1;
        tok[n++] = p;
        while (*p && *p != ' ' && *p != '\t' && *p != '\r' && *p != '\n') p++;
        if (*p) *p++ = '\0';
    }
    return n;
}

static int parse_i64(const char *s, long long *out)
{
    char *end = NULL;
    long long v;

    if (!s || !*s) return 0;
    errno = 0;
    v = strtoll(s, &end, 10);
    if (errno != 0 || end == s || *end != '\0') return 0;
    *out = v;
    return 1;
}

static void *stdin_thread(void *arg)
{
    char line[1024];
    (void)arg;

    for (;;) {
        size_t len;
        char *tok[8];
        int n;

        if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) break;
        if (!fgets(line, sizeof(line), stdin)) {
            stop_normal();
            break;
        }
        len = strlen(line);
        if (len == sizeof(line) - 1u && line[len - 1u] != '\n') {
            int c;
            while ((c = getchar()) != '\n' && c != EOF) { }
            stop_error("bad_command reason=line_too_long");
            break;
        }
        if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) break;

        n = split_tokens(line, tok, 8);
        if (n < 0) {
            stop_error("bad_command reason=too_many_tokens");
            break;
        }
        if (n == 0) continue;

        if (strcmp(tok[0], "P") == 0) {
            uint64_t now_ns;
            if (n != 1) {
                stop_error("bad_command reason=bad_P");
                break;
            }
            now_ns = ticks_to_ns(mach_absolute_time());
            emit_line("P %llu", (unsigned long long)now_ns);
            continue;
        }

        if (strcmp(tok[0], "X") == 0) {
            atomic_store_explicit(&cancel_pending, 1, memory_order_release);
            for(int i=0;i<400 && atomic_load_explicit(&cancel_pending, memory_order_acquire);i++) sleep_ms(1);
            if (atomic_load(&cancel_pending)) { stop_error("cancel_timeout"); break; }
            emit_line("OK");
            continue;
        }

        if (strcmp(tok[0], "Q") == 0) {
            if (n != 1) {
                stop_error("bad_command reason=bad_Q");
                break;
            }
            stop_normal();
            break;
        }

        if (strcmp(tok[0], "A") == 0) {
            long long id_v = 0, target_v = 0, freq_v = 0, ms_v = 0;
            uint64_t target_ns;
            uint64_t now_ns;
            uint64_t floor_ns;
            uint64_t rendered;
            Pulse p;

            if (n != 5) {
                stop_error("bad_command reason=bad_A_arity");
                break;
            }
            if (!parse_i64(tok[1], &id_v) || id_v < (long long)INT32_MIN ||
                id_v > (long long)INT32_MAX) {
                stop_error("bad_command reason=bad_id");
                break;
            }
            if (!parse_i64(tok[2], &target_v)) {
                stop_error("invalid_timestamp reason=parse_target");
                break;
            }
            if (!parse_i64(tok[3], &freq_v) || freq_v <= 0 || freq_v >= SAMPLE_RATE / 2) {
                stop_error("bad_command reason=bad_freq");
                break;
            }
            if (!parse_i64(tok[4], &ms_v) || ms_v <= 0 || ms_v > MAX_DURATION_MS) {
                stop_error("bad_command reason=bad_duration");
                break;
            }
            if (target_v <= 0) {
                stop_error("invalid_timestamp id=%d target_ns=%lld reason=not_positive",
                           (int)id_v, target_v);
                break;
            }

            target_ns = (uint64_t)target_v;
            now_ns = ticks_to_ns(mach_absolute_time());
            floor_ns = now_ns + MIN_LEAD_NS;
            rendered = atomic_load_explicit(&g_rendered_until_ns, memory_order_relaxed);
            if (rendered > now_ns) {
                uint64_t rfloor = rendered + MIN_LEAD_NS;
                if (rfloor > floor_ns) floor_ns = rfloor;
            }
            if (target_ns <= floor_ns) {
                stop_error("invalid_timestamp id=%d target_ns=%llu now_ns=%llu min_target_ns=%llu",
                           (int)id_v, (unsigned long long)target_ns,
                           (unsigned long long)now_ns, (unsigned long long)floor_ns);
                break;
            }

            p.target_host_ns = target_ns;
            p.id = (int32_t)id_v;
            p.freq_hz = (int32_t)freq_v;
            p.dur_ms = (int32_t)ms_v;
            p.nframes = (int32_t)(48LL * ms_v);
            if (!pulse_push(&p)) {
                stop_error("queue_full pending=%u id=%d", (unsigned)PULSE_RING_CAP, p.id);
                break;
            }
            emit_line("OK");
            continue;
        }

        stop_error("bad_command reason=unknown_cmd");
        break;
    }
    return NULL;
}

/* ---------- main ---------- */

int main(void)
{
    AudioDeviceID dev = kAudioObjectUnknown;
    AudioComponentDescription desc;
    AudioComponent comp = NULL;
    AudioUnit unit = NULL;
    AudioStreamBasicDescription fmt;
    AURenderCallbackStruct cb;
    OSStatus st = noErr;
    const char *stage = "init";
    int inited = 0, started = 0, evt_started = 0, prc = 0;
    pthread_t tid;
    UInt32 v_devlat = 0, v_streamlat = 0, v_safe = 0, v_io = 0, v_trans = 0;
    int ok_devlat = 0, ok_streamlat = 0, ok_safe = 0, ok_io = 0, ok_trans = 0;
    Float64 au_lat = 0.0;
    UInt32 au_lat_sz = (UInt32)sizeof(au_lat);
    int ok_au_lat = 0;
    Float64 nom = 0.0, act = 0.0, dev_rate = 0.0;
    int ok_nom = 0, ok_act = 0, ok_rate = 0;
    char s_devlat[32], s_streamlat[32], s_safe[32], s_io[32];
    char s_trans[32], s_au[32], s_rate[32];
    volatile double sin_warm;

    (void)setvbuf(stdout, NULL, _IOLBF, 0);

    if (mach_timebase_info(&g_tb) != KERN_SUCCESS || g_tb.numer == 0 || g_tb.denom == 0) {
        emit_line("ERR setup stage=timebase status=-1");
        return 1;
    }

    /* Resolve libm once outside the real-time callback. */
    sin_warm = sin(0.123456789);
    (void)sin_warm;

    if (!hal_default_output_device(&dev)) {
        emit_line("ERR setup stage=default_output status=-1");
        return 1;
    }
    g_device_id = dev;

    desc.componentType = kAudioUnitType_Output;
    desc.componentSubType = kAudioUnitSubType_DefaultOutput;
    desc.componentManufacturer = kAudioUnitManufacturer_Apple;
    desc.componentFlags = 0;
    desc.componentFlagsMask = 0;
    comp = AudioComponentFindNext(NULL, &desc);
    if (!comp) {
        emit_line("ERR setup stage=find_component status=-1");
        return 1;
    }

    stage = "instance_new";
    st = AudioComponentInstanceNew(comp, &unit);
    if (st != noErr) {
        unit = NULL;
        goto setup_fail;
    }
    if (!unit) {
        st = -1;
        goto setup_fail;
    }

    memset(&fmt, 0, sizeof(fmt));
    fmt.mSampleRate = (Float64)SAMPLE_RATE;
    fmt.mFormatID = kAudioFormatLinearPCM;
    fmt.mFormatFlags = kAudioFormatFlagIsFloat | kAudioFormatFlagIsPacked |
                       kAudioFormatFlagIsNonInterleaved;
    fmt.mBytesPerPacket = 4;
    fmt.mFramesPerPacket = 1;
    fmt.mBytesPerFrame = 4;
    fmt.mChannelsPerFrame = 2;
    fmt.mBitsPerChannel = 32;
    stage = "set_stream_format";
    st = AudioUnitSetProperty(unit, kAudioUnitProperty_StreamFormat,
                              kAudioUnitScope_Input, 0, &fmt, (UInt32)sizeof(fmt));
    if (st != noErr) goto setup_fail;

    cb.inputProc = render_cb;
    cb.inputProcRefCon = NULL;
    stage = "set_render_callback";
    st = AudioUnitSetProperty(unit, kAudioUnitProperty_SetRenderCallback,
                              kAudioUnitScope_Input, 0, &cb, (UInt32)sizeof(cb));
    if (st != noErr) goto setup_fail;

    stage = "initialize";
    st = AudioUnitInitialize(unit);
    if (st != noErr) goto setup_fail;
    inited = 1;

    /* Reset callback state before the first render callback can run. */
    g_cb_faulted = 0;
    g_cb_have_prev = 0;
    g_cb_prev_host_ticks = 0;
    memset(g_active, 0, sizeof(g_active));

    stage = "pthread_event";
    prc = pthread_create(&g_event_tid, NULL, event_thread, NULL);
    if (prc != 0) {
        st = (OSStatus)prc;
        goto setup_fail;
    }
    evt_started = 1;

    stage = "start";
    st = AudioOutputUnitStart(unit);
    if (st != noErr) goto setup_fail;
    started = 1;

    /* Let the first callbacks run; fail before READY if timestamps are invalid. */
    sleep_ms(25);
    if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) goto cleanup;

    ok_devlat = hal_get_dev_u32(g_device_id, kAudioDevicePropertyLatency, 0, &v_devlat);
    ok_streamlat = hal_output_stream_latency(g_device_id, &v_streamlat);
    ok_safe = hal_get_dev_u32(g_device_id, kAudioDevicePropertySafetyOffset, 0, &v_safe);
    ok_io = hal_get_dev_u32(g_device_id, kAudioDevicePropertyBufferFrameSize, 1, &v_io);
    ok_trans = hal_get_dev_u32(g_device_id, kAudioDevicePropertyTransportType, 1, &v_trans);

    ok_au_lat = (AudioUnitGetProperty(unit, kAudioUnitProperty_Latency,
                                      kAudioUnitScope_Global, 0,
                                      &au_lat, &au_lat_sz) == noErr &&
                 au_lat_sz == (UInt32)sizeof(au_lat));

    ok_nom = hal_get_f64(g_device_id, kAudioDevicePropertyNominalSampleRate,
                         kAudioObjectPropertyScopeGlobal, &nom);
    ok_act = hal_get_f64(g_device_id, kAudioDevicePropertyActualSampleRate,
                         kAudioObjectPropertyScopeGlobal, &act);
    g_have_nominal = ok_nom;
    g_initial_nominal_rate = nom;
    g_have_actual = ok_act;
    g_initial_actual_rate = act;
    if (ok_act) {
        dev_rate = act;
        ok_rate = 1;
    } else if (ok_nom) {
        dev_rate = nom;
        ok_rate = 1;
    }

    if (ok_devlat) (void)snprintf(s_devlat, sizeof(s_devlat), "%u", (unsigned)v_devlat);
    else (void)snprintf(s_devlat, sizeof(s_devlat), "-1");
    if (ok_streamlat) (void)snprintf(s_streamlat, sizeof(s_streamlat), "%u", (unsigned)v_streamlat);
    else (void)snprintf(s_streamlat, sizeof(s_streamlat), "-1");
    if (ok_safe) (void)snprintf(s_safe, sizeof(s_safe), "%u", (unsigned)v_safe);
    else (void)snprintf(s_safe, sizeof(s_safe), "-1");
    if (ok_io) (void)snprintf(s_io, sizeof(s_io), "%u", (unsigned)v_io);
    else (void)snprintf(s_io, sizeof(s_io), "-1");
    if (ok_trans) (void)snprintf(s_trans, sizeof(s_trans), "%u", (unsigned)v_trans);
    else (void)snprintf(s_trans, sizeof(s_trans), "-1");
    if (ok_au_lat) (void)snprintf(s_au, sizeof(s_au), "%.9f", au_lat);
    else (void)snprintf(s_au, sizeof(s_au), "-1");
    if (ok_rate) (void)snprintf(s_rate, sizeof(s_rate), "%.6f", dev_rate);
    else (void)snprintf(s_rate, sizeof(s_rate), "-1");

    stage = "pthread_monitor";
    prc = pthread_create(&tid, NULL, monitor_thread, NULL);
    if (prc != 0) {
        st = (OSStatus)prc;
        goto setup_fail;
    }
    (void)pthread_detach(tid);

    stage = "pthread_stdin";
    prc = pthread_create(&tid, NULL, stdin_thread, NULL);
    if (prc != 0) {
        st = (OSStatus)prc;
        goto setup_fail;
    }
    (void)pthread_detach(tid);

    if (atomic_load_explicit(&g_stop, memory_order_acquire) != STOP_RUNNING) goto cleanup;

    emit_line("READY client_rate=48000 client_channels=2 format=float32_noninterleaved "
              "device_rate=%s transport_type=%s io_period_frames=%s "
              "device_latency_frames=%s output_stream_latency_frames=%s "
              "safety_offset_frames=%s au_latency_sec=%s",
              s_rate, s_trans, s_io, s_devlat, s_streamlat, s_safe, s_au);

    wait_stop_ready();
    goto cleanup;

setup_fail:
    stop_error("setup stage=%s status=%d", stage, (int)st);

cleanup:
    wait_stop_ready();
    if (started) {
        (void)AudioOutputUnitStop(unit);
        started = 0;
    }
    if (inited) {
        (void)AudioUnitUninitialize(unit);
        inited = 0;
    }
    if (unit) {
        (void)AudioComponentInstanceDispose(unit);
        unit = NULL;
    }
    atomic_store_explicit(&g_au_stopped, 1, memory_order_release);
    if (evt_started) {
        (void)pthread_join(g_event_tid, NULL);
    }
    (void)fflush(stdout);
    return (g_stop_reason == REASON_NORMAL) ? 0 : 1;
}

