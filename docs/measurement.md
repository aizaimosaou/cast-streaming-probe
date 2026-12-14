# Reproduce the comparison

## Speaker owner

Use an idle speaker on your own LAN at low volume. A session can interrupt playback. Start with the normal 400 ms run described in the [README](../README.md). Stop if the sound is uncomfortable. Report whether you heard a steady 10-second tone, any dropouts, OS, CPU and firmware. A recording is optional. Do not use a development root on hardware.

## Developer

Build the Go program using the README. Use independent sessions with the same receiver, source, target, volume and network. The following example assumes a private lab speaker. Replace the IP. The off run may fail or remain silent. Run the commands separately.

```sh
./HomeMaxProbe -ip 192.168.1.50 -delay 100 -sr on -evidence periodic.evidence
./HomeMaxProbe -ip 192.168.1.50 -delay 100 -sr on -sr-interval 30000 -evidence initial.evidence
./HomeMaxProbe -ip 192.168.1.50 -delay 100 -sr off -evidence none.evidence
```

On Windows use .\\HomeMaxProbe.exe. Each report requires a fresh filename. Repeating at 400 and 40 ms is optional. Leave the adaptive extension disabled. Use the same program for all runs. Each session has new IDs and keys.

## Linux software reproduction

The example results use the standalone dummy [Open Screen receiver](https://chromium.googlesource.com/openscreen/+/dd57df508f463f65df35ee297564707969e1e789/cast/standalone_receiver/). Build cast_receiver separately following that revision's build instructions. Our GN options are in [receiver-args.gn](receiver-args.gn). The local checkout also had sender-side build and observation changes. No receiver logic changes were made. The Go build does not require this checkout.

Set RECEIVER and PROBE to absolute executable paths. Run the following in bash on Linux in an isolated test environment. This starts a fresh receiver for each trial, uses a temporary local test CA and removes its private key on exit. Keep the receiver logs private.

```bash
set -eu
umask 077
work=$(mktemp -d)
echo "$work"
cd "$work"
"$RECEIVER" -g
cert=generated_root_cast_receiver.crt
key=generated_root_cast_receiver.key
trap 'rm -f "$key"' EXIT
for tag in 400-off 400-on 100-off 100-on 40-off 40-on 100-initial; do
  delay=${tag%-*}
  mode=${tag#*-}
  interval=500
  if [ "$mode" = initial ]; then mode=on; interval=30000; fi
  timeout -k 2 38 "$RECEIVER" -q -x -d "$cert" -p "$key" -r 18018 lo >"$tag.receiver" 2>&1 &
  pid=$!
  sleep 1
  kill -0 "$pid"
  rc=0
  "$PROBE" -ip 127.0.0.1 -port 18018 -dev-root "$cert" -delay "$delay" -sr "$mode" -sr-interval "$interval" -evidence "$tag.evidence" || rc=$?
  echo "$tag exit=$rc"
  kill "$pid" 2>/dev/null || true
  wait "$pid" || true
done
```

For independent send counts on Linux prefix the probe invocation with `strace -qq -f -s 2 -xx -e trace=write -o "$tag.trace"`. Count successful UDP writes starting with 80 c8 (SR) or 80 e0 (this probe's marked payload type 96). Trace files are local debugging material. Counts verify sends, not delivery. Do not equate no feedback with a measured zero delay.

## Acoustic follow-up

To measure relative offset, record a distinct local reference and speaker output on one recorder. Keep both paths and distances fixed. Measure corresponding peak differences over repeated runs. Calibrate reference latency, clock alignment and propagation before stating absolute end-to-end latency. A phone recording of the speaker alone lacks the send-time reference. Long-term drift needs a longer common source and a stable reference. The 12-second probe provides neither a local reference nor a long-running stream.
