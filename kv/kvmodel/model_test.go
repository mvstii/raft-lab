package kvmodel

import (
	"math"
	"testing"
	"time"

	"github.com/anishathalye/porcupine"
)

func put(c int, k, v string, call, ret int64) porcupine.Operation {
	return porcupine.Operation{ClientId: c, Input: Input{Op: Put, Key: k, Value: v}, Output: Output{}, Call: call, Return: ret}
}

func app(c int, k, v string, call, ret int64) porcupine.Operation {
	return porcupine.Operation{ClientId: c, Input: Input{Op: Append, Key: k, Value: v}, Output: Output{}, Call: call, Return: ret}
}

func get(c int, k, out string, call, ret int64) porcupine.Operation {
	return porcupine.Operation{ClientId: c, Input: Input{Op: Get, Key: k}, Output: Output{Value: out}, Call: call, Return: ret}
}

func check(ops []porcupine.Operation) porcupine.CheckResult {
	r, _ := porcupine.CheckOperationsVerbose(Model(), ops, 10*time.Second)
	return r
}

func TestModel(t *testing.T) {
	tests := []struct {
		name string
		ops  []porcupine.Operation
		want porcupine.CheckResult
	}{
		{"bos", nil, porcupine.Ok},
		{"get ilk deger bos", []porcupine.Operation{get(0, "a", "", 1, 2)}, porcupine.Ok},
		{"put sonra get", []porcupine.Operation{put(0, "a", "x", 1, 2), get(1, "a", "x", 3, 4)}, porcupine.Ok},
		{"eski okuma", []porcupine.Operation{put(0, "a", "x", 1, 2), get(1, "a", "", 3, 4)}, porcupine.Illegal},
		{"es zamanli get iki sonuc", []porcupine.Operation{put(0, "a", "x", 1, 10), get(1, "a", "", 2, 3), get(2, "a", "x", 4, 5)}, porcupine.Ok},
		{"append birikir", []porcupine.Operation{app(0, "a", "1;", 1, 2), app(1, "a", "2;", 3, 4), get(2, "a", "1;2;", 5, 6)}, porcupine.Ok},
		{"append ters sira", []porcupine.Operation{app(0, "a", "1;", 1, 2), app(1, "a", "2;", 3, 4), get(2, "a", "2;1;", 5, 6)}, porcupine.Illegal},
		{"cift append gorunur", []porcupine.Operation{app(0, "a", "1;", 1, 2), get(1, "a", "1;1;", 3, 4)}, porcupine.Illegal},
		{"belirsiz put uygulanmis", []porcupine.Operation{put(0, "a", "x", 1, math.MaxInt64), get(1, "a", "x", 3, 4)}, porcupine.Ok},
		{"belirsiz put uygulanmamis", []porcupine.Operation{put(0, "a", "x", 1, math.MaxInt64), get(1, "a", "", 3, 4)}, porcupine.Ok},
		{"belirsiz put sonra gorunup kaybolmaz", []porcupine.Operation{put(0, "a", "x", 1, math.MaxInt64), get(1, "a", "x", 3, 4), get(1, "a", "", 5, 6)}, porcupine.Illegal},
		{"anahtarlar bagimsiz", []porcupine.Operation{put(0, "a", "x", 1, 2), put(0, "b", "y", 3, 4), get(1, "a", "x", 5, 6), get(1, "b", "y", 7, 8)}, porcupine.Ok},
		{"bolme: b'de ihlal a'yi maskelemez", []porcupine.Operation{put(0, "a", "x", 1, 2), get(1, "a", "x", 3, 4), put(0, "b", "y", 5, 6), get(1, "b", "", 7, 8)}, porcupine.Illegal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := check(tc.ops); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestPartitionPerKey(t *testing.T) {
	ops := []porcupine.Operation{put(0, "a", "x", 1, 2), put(0, "b", "y", 3, 4), get(1, "a", "x", 5, 6)}
	parts := Model().Partition(ops)
	if len(parts) != 2 {
		t.Fatalf("partitions = %d, want 2", len(parts))
	}
	n := 0
	for _, p := range parts {
		n += len(p)
		for _, o := range p {
			if o.Input.(Input).Key != p[0].Input.(Input).Key {
				t.Fatal("karisik anahtar")
			}
		}
	}
	if n != len(ops) {
		t.Fatalf("toplam %d", n)
	}
}

func TestDescribeOperation(t *testing.T) {
	m := Model()
	if s := m.DescribeOperation(Input{Op: Get, Key: "k"}, Output{Value: "v"}); s != "get(k) -> v" {
		t.Fatal(s)
	}
}
