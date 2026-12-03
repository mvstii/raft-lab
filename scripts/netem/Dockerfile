# Adım 11: netem ölçümü ve -race için tek kullanımlık imaj. Depo imaja kopyalanır
# (bağlama yok); neyin girdiği Dockerfile.dockerignore beyaz listesindedir.
FROM golang:1.27.4

RUN apt-get update \
	&& apt-get install -y --no-install-recommends iproute2 iputils-ping \
	&& rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN go build -o /usr/local/bin/raftd ./cmd/raftd \
	&& go build -o /usr/local/bin/raftbench ./cmd/raftbench
