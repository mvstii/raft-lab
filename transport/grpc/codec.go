package grpc

import (
	"fmt"

	"google.golang.org/grpc/mem"

	"github.com/mvstii/raft-lab/kv"
	pb "github.com/mvstii/raft-lab/raft/raftpb"
	"github.com/mvstii/raft-lab/transport/grpc/wire"
)

// ack alansız mesajdır: Raft.Stream yanıtı ve Status isteği.
type ack struct{}

// codec wire paketini gRPC'ye bağlar (K44). Küresel kayıt yapılmaz; sunucu ve istemci zorlar.
type codec struct{}

func (codec) Name() string { return "raftwire" }

func (codec) Marshal(v any) (mem.BufferSlice, error) {
	var b []byte
	switch m := v.(type) {
	case *pb.Message:
		b = wire.MarshalMessage(*m)
	case *kv.Command:
		b = wire.MarshalRequest(*m)
	case *wire.Response:
		b = wire.MarshalResponse(*m)
	case *wire.Status:
		b = wire.MarshalStatus(*m)
	case *ack:
		b = wire.MarshalStatusRequest()
	default:
		return nil, fmt.Errorf("grpc: cannot marshal %T", v)
	}
	return mem.BufferSlice{mem.SliceBuffer(b)}, nil
}

func (codec) Unmarshal(data mem.BufferSlice, v any) (err error) {
	b := data.Materialize()
	switch m := v.(type) {
	case *pb.Message:
		*m, err = wire.UnmarshalMessage(b)
	case *kv.Command:
		*m, err = wire.UnmarshalRequest(b)
	case *wire.Response:
		*m, err = wire.UnmarshalResponse(b)
	case *wire.Status:
		*m, err = wire.UnmarshalStatus(b)
	case *ack:
		err = wire.UnmarshalStatusRequest(b)
	default:
		err = fmt.Errorf("grpc: cannot unmarshal %T", v)
	}
	return err
}
