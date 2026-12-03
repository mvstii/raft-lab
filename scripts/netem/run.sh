#!/usr/bin/env bash
# Adım 11 koşu betiği (ana makinede). Yetki: yalnız --cap-add NET_ADMIN; ağ yok
# (yalnız konteynerin lo'su), bağlama yok, konteynerler --rm.
# Kullanım: scripts/netem/run.sh build|base|netem|race
set -euo pipefail

root=$(cd "$(dirname "$0")/../.." && pwd)
img=raft-lab-netem:h7

# Git Bash konteyner içi yolları Windows yoluna çevirmesin.
inside() {
	MSYS_NO_PATHCONV=1 docker run --rm --network none "$@"
}

case ${1:-} in
build)
	docker build -t "$img" -f "$root/scripts/netem/Dockerfile" "$root"
	;;
base)
	inside "$img" bash /src/scripts/netem/inner.sh base
	;;
netem)
	inside --cap-add NET_ADMIN "$img" bash /src/scripts/netem/inner.sh netem
	;;
race)
	inside "$img" go test -race -count=1 ./...
	;;
*)
	echo "kullanım: $0 build|base|netem|race" >&2
	exit 2
	;;
esac
