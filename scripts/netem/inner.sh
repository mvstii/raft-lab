#!/usr/bin/env bash
# Konteyner İÇİNDE çalışır (run.sh çağırır). tc yalnız konteynerin kendi lo
# arayüzüne uygulanır. Kullanım: inner.sh base|netem
set -euo pipefail

if [[ ! -f /.dockerenv ]]; then
	echo "inner.sh yalnız konteyner içinde çalışır" >&2
	exit 1
fi

netem=(delay 50ms 20ms loss 2%)
mode=${1:?kullanım: inner.sh base|netem}
bench=(raftbench)
common=(-raftd /usr/local/bin/raftd -data /tmp/bench)

echo "== kernel $(uname -r), mode=$mode"
echo "== tc qdisc show dev lo (önce)"
tc qdisc show dev lo

case $mode in
base)
	extra=()
	;;
netem)
	tc qdisc add dev lo root netem "${netem[@]}"
	echo "== tc qdisc show dev lo (sonra)"
	tc qdisc show dev lo
	# RTT ~100 ms: varsayılan 100 ms Status sınırı yanıtların yarısını keserdi.
	extra=(-status-timeout 1s)
	;;
*)
	echo "bilinmeyen mod: $mode" >&2
	exit 2
	;;
esac

echo "== ping 127.0.0.1"
ping -q -c 100 -i 0.2 127.0.0.1 | tail -n 3

echo "== failover -n 20 ${extra[*]}"
"${bench[@]}" failover -n 20 "${common[@]}" "${extra[@]}"

# 256: eş başına tek uçuşta birikme >= 64 girdi olduğunda ack zinciri (K54).
echo "== write -c 1,16,64,256 -d 20s -warmup 3s ${extra[*]}"
"${bench[@]}" write -c 1,16,64,256 -d 20s -warmup 3s "${common[@]}" "${extra[@]}"

echo "== fsync -d 10s"
"${bench[@]}" fsync -d 10s -data /tmp/bench

echo "== tc -s qdisc show dev lo (bitiş)"
tc -s qdisc show dev lo
