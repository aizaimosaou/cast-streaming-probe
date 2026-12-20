#!/usr/bin/env python3
"""Offline report for P21 session record directories (stdlib only)."""

import csv
import json
import math
import sys
from pathlib import Path

WINDOW_MS = 10_000
LATE_THRESHOLD = 3
CONSECUTIVE_WINDOWS = 2
HIST_KEYS = ("1-5", "6-10", "11-20", "21-50", "51-100", ">100")
DIAG_KEYS = (
    "frame", "rtt_us", "rtt_samples", "feedback_age_us", "ack_gap",
    "gc_count", "gc_pause_us",
)
NOTE_MISSING = "missing play reports are not packet loss"
NOTE_DIAG = (
    "GC/RTT/feedback_age/ack_gap are clues only, not attribution; "
    "gc deltas are increases between successive diag.csv rows"
)


def as_int(value):
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value
    if isinstance(value, float):
        return int(value) if value.is_integer() else None
    text = str(value).strip()
    if not text or text.upper() in ("NA", "N/A", "NONE", "NULL", "-"):
        return None
    try:
        return int(text)
    except ValueError:
        try:
            number = float(text)
        except ValueError:
            return None
        return int(number) if number.is_integer() else None


def positive_number(value):
    if value is None or isinstance(value, bool):
        return None
    if isinstance(value, int):
        return value if value > 0 else None
    if isinstance(value, float):
        if not math.isfinite(value) or value <= 0:
            return None
        return int(value) if value.is_integer() else value
    try:
        number = float(str(value).strip())
    except ValueError:
        return None
    if not math.isfinite(number) or number <= 0:
        return None
    return int(number) if number.is_integer() else number


def percentile(sorted_values, p):
    if not sorted_values:
        return None
    # Nearest-rank, matching media.go's p95 calculation.
    index = (len(sorted_values) * p + 99) // 100 - 1
    return sorted_values[max(0, min(index, len(sorted_values) - 1))]


def send_stats(values):
    ordered = sorted(v for v in values if v is not None)
    if not ordered:
        return {
            "count": 0, "min_us": None, "p50_us": None,
            "p95_us": None, "p99_us": None, "max_us": None,
        }
    return {
        "count": len(ordered),
        "min_us": ordered[0],
        "p50_us": percentile(ordered, 50),
        "p95_us": percentile(ordered, 95),
        "p99_us": percentile(ordered, 99),
        "max_us": ordered[-1],
    }


def load_csv(path):
    """Return (rows, error). rows is None when the file does not exist."""
    if not path.is_file():
        return None, None
    try:
        with path.open("r", encoding="utf-8-sig", newline="") as handle:
            reader = csv.DictReader(handle)
            if reader.fieldnames is None:
                return [], None
            reader.fieldnames = [
                name.strip() if isinstance(name, str) else name
                for name in reader.fieldnames
            ]
            rows = []
            for raw in reader:
                row = {}
                for key, value in raw.items():
                    if key is None:
                        continue
                    row[key.strip()] = value.strip() if isinstance(value, str) else value
                rows.append(row)
            return rows, None
    except (OSError, csv.Error, UnicodeDecodeError) as exc:
        return [], str(exc)


def to_ranges(frames):
    ranges = []
    for frame in sorted(frames):
        if ranges and frame == ranges[-1][1] + 1:
            ranges[-1][1] = frame
        else:
            ranges.append([frame, frame])
    return ranges


def resolve_frame_ms(hint, send_rows):
    frame_ms = positive_number(hint)
    if frame_ms is not None:
        return frame_ms
    for prev, cur in zip(send_rows, send_rows[1:]):
        if None in (prev["frame"], cur["frame"], prev["rtp64"], cur["rtp64"]):
            continue
        df = cur["frame"] - prev["frame"]
        dr = cur["rtp64"] - prev["rtp64"]
        if df and dr > 0:
            value = dr / df / 48.0
            if value > 0:
                return int(value) if abs(value - round(value)) < 1e-9 else value
    return 20


def window_index(frame, frame_ms):
    if isinstance(frame_ms, int):
        return (frame * frame_ms) // WINDOW_MS
    return math.floor(frame * frame_ms / WINDOW_MS)


def window_start(window, frame_ms):
    if isinstance(frame_ms, int):
        return (window * WINDOW_MS + frame_ms - 1) // frame_ms
    return math.ceil(window * WINDOW_MS / frame_ms)


def window_end(window, frame_ms):
    if isinstance(frame_ms, int):
        return ((window + 1) * WINDOW_MS + frame_ms - 1) // frame_ms - 1
    return math.ceil((window + 1) * WINDOW_MS / frame_ms) - 1


def frames_per_window(frame_ms):
    if isinstance(frame_ms, int) and WINDOW_MS % frame_ms == 0:
        return WINDOW_MS // frame_ms
    value = WINDOW_MS / frame_ms
    return int(value) if float(value).is_integer() else value


def late_histogram(values):
    buckets = {key: 0 for key in HIST_KEYS}
    for value in values:
        if value <= 5:
            key = "1-5"
        elif value <= 10:
            key = "6-10"
        elif value <= 20:
            key = "11-20"
        elif value <= 50:
            key = "21-50"
        elif value <= 100:
            key = "51-100"
        else:
            key = ">100"
        buckets[key] += 1
    return buckets


def late_window_stats(positive_late, frame_ms):
    counts = {}
    max_late = {}
    for frame, late_ms in positive_late.items():
        window = window_index(frame, frame_ms)
        counts[window] = counts.get(window, 0) + 1
        if window not in max_late or late_ms > max_late[window]:
            max_late[window] = late_ms

    nonempty = []
    for window in sorted(counts):
        count = counts[window]
        nonempty.append({
            "window": window,
            "start_frame": window_start(window, frame_ms),
            "end_frame": window_end(window, frame_ms),
            "late_count": count,
            "max_late_ms": max_late[window],
            "threshold_met": count >= LATE_THRESHOLD,
        })

    crossed_pairs = []
    candidate_windows = set()
    for window in counts:
        candidate_windows.add(window)
        candidate_windows.add(window - 1)
    max_pair_min = 0
    for window in sorted(candidate_windows):
        first = counts.get(window, 0)
        second = counts.get(window + 1, 0)
        max_pair_min = max(max_pair_min, min(first, second))
        if first >= LATE_THRESHOLD and second >= LATE_THRESHOLD:
            crossed_pairs.append({
                "windows": [window, window + 1],
                "start_frame": window_start(window, frame_ms),
                "end_frame": window_end(window + 1, frame_ms),
                "late_counts": [first, second],
            })

    return {
        "window_seconds": WINDOW_MS // 1000,
        "frames_per_window": frames_per_window(frame_ms),
        "threshold": LATE_THRESHOLD,
        "consecutive_windows": CONSECUTIVE_WINDOWS,
        "max_window_late": max(counts.values(), default=0),
        "max_consecutive_pair_min": max_pair_min,
        "crossed": bool(crossed_pairs),
        "crossed_pairs": crossed_pairs,
        "nonempty_windows": nonempty,
    }


def analyze_stream(root, channel, dirname, frame_ms_hint):
    directory = root / dirname
    send_raw, send_error = load_csv(directory / "send.csv")
    events_raw, events_error = load_csv(directory / "events.csv")
    diag_raw, diag_error = load_csv(directory / "diag.csv")

    missing_files = []
    errors = []
    for filename, rows, error in (
        ("send.csv", send_raw, send_error),
        ("events.csv", events_raw, events_error),
        ("diag.csv", diag_raw, diag_error),
    ):
        if rows is None:
            missing_files.append(filename)
        elif error:
            errors.append(f"{filename}: {error}")

    send_rows = []
    for raw in send_raw or []:
        send_rows.append({
            "frame": as_int(raw.get("frame")),
            "rtp64": as_int(raw.get("rtp64")),
            "late_us": as_int(raw.get("late_us")),
        })

    send_map = {}
    for row in send_rows:
        if row["frame"] is not None:
            send_map[row["frame"]] = {
                "frame": row["frame"],
                "rtp64": row["rtp64"],
                "late_us": row["late_us"],
            }
    sent_frames = sorted({row["frame"] for row in send_rows if row["frame"] is not None})
    send_values = [row["late_us"] for row in send_rows if row["late_us"] is not None]
    frame_ms = resolve_frame_ms(frame_ms_hint, send_rows)

    play = {}
    for raw in events_raw or []:
        frame = as_int(raw.get("frame"))
        kind = as_int(raw.get("kind"))
        value = as_int(raw.get("value"))
        if kind == 0 and frame is not None and value is not None and frame not in play:
            play[frame] = value

    missing_frames = [frame for frame in sent_frames if frame not in play]
    positive_late = {frame: value for frame, value in play.items() if value > 0}
    late_values = sorted(positive_late.values())

    diag_rows = []
    for raw in diag_raw or []:
        row = {key: as_int(raw.get(key)) for key in DIAG_KEYS}
        if row["frame"] is not None:
            diag_rows.append(row)
    diag_rows.sort(key=lambda row: row["frame"])

    previous = None
    for row in diag_rows:
        row["_prev_frame"] = previous["frame"] if previous is not None else None
        for key in ("gc_count", "gc_pause_us"):
            if previous is not None and row[key] is not None and previous[key] is not None:
                row[key + "_delta"] = row[key] - previous[key]
            else:
                row[key + "_delta"] = None
        previous = row

    gc_increments = [
        row for row in diag_rows
        if (row["gc_count_delta"] or 0) > 0 or (row["gc_pause_us_delta"] or 0) > 0
    ]

    def nearest_diag(frame):
        if not diag_rows:
            return None
        best = min(diag_rows, key=lambda row: (abs(row["frame"] - frame), row["frame"]))
        result = {
            "frame": best["frame"],
            "distance_frames": abs(best["frame"] - frame),
            "diag_minus_frame": best["frame"] - frame,
        }
        for key in (
            "rtt_us", "rtt_samples", "feedback_age_us", "ack_gap",
            "gc_count", "gc_pause_us", "gc_count_delta", "gc_pause_us_delta",
        ):
            result[key] = best[key]
        return result

    def nearest_gc_increment(frame):
        if not gc_increments:
            return None
        best = min(gc_increments, key=lambda row: (abs(row["frame"] - frame), row["frame"]))
        prev_frame = best["_prev_frame"]
        low = prev_frame if prev_frame is not None else best["frame"]
        high = best["frame"]
        if low > high:
            low, high = high, low
        if low <= frame <= high:
            interval_distance = 0
        elif frame < low:
            interval_distance = low - frame
        else:
            interval_distance = frame - high
        return {
            "from_diag_frame": prev_frame,
            "to_diag_frame": best["frame"],
            "distance_frames": abs(best["frame"] - frame),
            "to_diag_minus_frame": best["frame"] - frame,
            "distance_to_interval_frames": interval_distance,
            "gc_count_delta": best["gc_count_delta"],
            "gc_pause_us_delta": best["gc_pause_us_delta"],
        }

    late_frames = []
    for frame in sorted(positive_late):
        late_frames.append({
            "frame": frame,
            "late_ms": positive_late[frame],
            "send": send_map.get(frame),
            "nearest_diag": nearest_diag(frame),
            "nearest_gc_increment": nearest_gc_increment(frame),
        })

    first_diag = diag_rows[0] if diag_rows else None
    last_diag = diag_rows[-1] if diag_rows else None

    def max_diag(key, allowed=lambda row: True):
        values = [row[key] for row in diag_rows if row[key] is not None and allowed(row)]
        return max(values) if values else None

    def cumulative_increase(key):
        if first_diag is None or first_diag[key] is None or last_diag[key] is None:
            return None
        return last_diag[key] - first_diag[key]

    diagnostics = {
        "available": diag_raw is not None,
        "samples": len(diag_rows),
        "gc_increment_samples": len(gc_increments),
        "gc_count_increase": cumulative_increase("gc_count"),
        "gc_pause_us_increase": cumulative_increase("gc_pause_us"),
        "max_rtt_us": max_diag("rtt_us", lambda row: row["rtt_samples"] != 0),
        "max_feedback_age_us": max_diag("feedback_age_us"),
        "max_ack_gap": max_diag("ack_gap"),
        "note": NOTE_DIAG,
    }

    report = {
        "channel": channel,
        "dir": dirname,
        "frame_ms": frame_ms,
        "send": send_stats(send_values),
        "play": {
            "sent_frames": len(sent_frames),
            "reported_play": len(play),
            "missing_play": len(missing_frames),
            "missing_play_ranges": to_ranges(missing_frames),
            "positive_late": len(late_values),
            "late_ms": {
                "count": len(late_values),
                "min_ms": late_values[0] if late_values else None,
                "p50_ms": percentile(late_values, 50),
                "p95_ms": percentile(late_values, 95),
                "p99_ms": percentile(late_values, 99),
                "max_ms": late_values[-1] if late_values else None,
                "histogram": late_histogram(late_values),
            },
        },
        "late_windows": late_window_stats(positive_late, frame_ms),
        "late_frames": late_frames,
        "diagnostics": diagnostics,
    }
    if missing_files:
        report["missing_files"] = missing_files
    if errors:
        report["errors"] = errors

    raw = {
        "send_values": send_values,
        "sent_frames": len(sent_frames),
        "reported_play": len(play),
        "missing_play": len(missing_frames),
        "positive_late": len(late_values),
        "max_late_ms": late_values[-1] if late_values else None,
        "max_window_late": report["late_windows"]["max_window_late"],
        "max_pair_min": report["late_windows"]["max_consecutive_pair_min"],
        "crossed": report["late_windows"]["crossed"],
    }
    return report, raw


def analyze_part(root, part):
    name = part.get("name")
    dirname = "" if name is None else str(name)
    kind = part.get("kind")
    frame_ms_hint = part.get("frame_ms")
    if kind == "dual":
        targets = [("L", dirname + "L"), ("R", dirname + "R")]
    else:
        targets = [("main", dirname)]

    streams = {}
    raw_by_stream = []
    for channel, directory_name in targets:
        stream_report, raw = analyze_stream(root, channel, directory_name, frame_ms_hint)
        streams[channel] = stream_report
        raw_by_stream.append((channel, raw))

    frame_ms = positive_number(frame_ms_hint)
    if frame_ms is None and streams:
        frame_ms = next(iter(streams.values()))["frame_ms"]
    if frame_ms is None:
        frame_ms = 20

    all_send_values = []
    for _, raw in raw_by_stream:
        all_send_values.extend(raw["send_values"])
    crossed_streams = [channel for channel, raw in raw_by_stream if raw["crossed"]]
    max_late_values = [
        raw["max_late_ms"] for _, raw in raw_by_stream if raw["max_late_ms"] is not None
    ]

    summary = {
        "send": send_stats(all_send_values),
        "sent_frames": sum(raw["sent_frames"] for _, raw in raw_by_stream),
        "reported_play": sum(raw["reported_play"] for _, raw in raw_by_stream),
        "missing_play": sum(raw["missing_play"] for _, raw in raw_by_stream),
        "positive_late": sum(raw["positive_late"] for _, raw in raw_by_stream),
        "max_send_late_us": max(all_send_values) if all_send_values else None,
        "max_play_late_ms": max(max_late_values) if max_late_values else None,
        "late_window_crossed": bool(crossed_streams),
        "crossed_streams": crossed_streams,
        "max_window_late": max(
            (raw["max_window_late"] for _, raw in raw_by_stream), default=0
        ),
        "max_consecutive_pair_min": max(
            (raw["max_pair_min"] for _, raw in raw_by_stream), default=0
        ),
    }
    return {
        "name": name,
        "kind": kind,
        "delay": part.get("delay"),
        "duration": part.get("duration"),
        "result": part.get("result"),
        "frame_ms": frame_ms,
        "summary": summary,
        "streams": streams,
    }


def build_report(root):
    timeline_path = root / "timeline.json"
    parts = json.loads(timeline_path.read_text(encoding="utf-8"))
    if isinstance(parts, dict):
        parts = parts.get("parts", parts.get("timeline"))
    if not isinstance(parts, list):
        raise ValueError("timeline.json must contain a list")
    segments = [analyze_part(root, part) for part in parts if isinstance(part, dict)]
    return {
        "record_dir": str(root),
        "notes": {
            "play_missing": NOTE_MISSING,
            "late_window_rule": (
                "10s non-overlapping windows; crossed = two consecutive windows "
                "each with >=3 positive play-delay frames"
            ),
            "diagnostics": NOTE_DIAG,
        },
        "segments": segments,
    }


def main(argv=None):
    argv = sys.argv if argv is None else argv
    if len(argv) != 2:
        print("usage: python3 offline/report.py RECORD_DIR", file=sys.stderr)
        return 2
    try:
        report = build_report(Path(argv[1]))
    except (OSError, ValueError) as exc:
        print(f"report.py: {exc}", file=sys.stderr)
        return 1
    print(json.dumps(report, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
