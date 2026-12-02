// Package kvmodel KV'nin porcupine doğrusallık modelidir (K39). kv/ paketi bağımsız
// kalsın diye ayrı alt pakettir; porcupine bağımlılığı yalnız burada izole edilir.
package kvmodel

import "github.com/anishathalye/porcupine"

// İşlem türleri (kv'deki Put/Get/Append ile aynı anlam; kv'ye bağımlılık yok).
const (
	Put uint8 = iota + 1
	Get
	Append
)

// Input bir işlemin girdisidir (tek anahtarlı).
type Input struct {
	Op    uint8
	Key   string
	Value string
}

// Output bir işlemin çıktısıdır; yalnız Get için anlamlıdır.
type Output struct {
	Value string
}

// Model anahtar başına bölünen porcupine modelidir. Bölüm durumu tek string'tir.
// Dönmemiş (belirsiz) Put/Append işlemleri çağıran tarafından Return=math.MaxInt64
// ile verilir (V2).
func Model() porcupine.Model {
	return porcupine.Model{
		Partition: func(history []porcupine.Operation) [][]porcupine.Operation {
			idx := map[string]int{}
			var parts [][]porcupine.Operation
			for _, op := range history {
				k := op.Input.(Input).Key
				i, ok := idx[k]
				if !ok {
					i = len(parts)
					idx[k] = i
					parts = append(parts, nil)
				}
				parts[i] = append(parts[i], op)
			}
			return parts
		},
		Init: func() interface{} { return "" },
		Step: func(state, input, output interface{}) (bool, interface{}) {
			s, in, out := state.(string), input.(Input), output.(Output)
			switch in.Op {
			case Put:
				return true, in.Value
			case Append:
				return true, s + in.Value
			case Get:
				return out.Value == s, s
			}
			return false, s
		},
		Equal: func(a, b interface{}) bool { return a.(string) == b.(string) },
		DescribeOperation: func(input, output interface{}) string {
			in, out := input.(Input), output.(Output)
			switch in.Op {
			case Put:
				return "put(" + in.Key + ", " + in.Value + ")"
			case Append:
				return "append(" + in.Key + ", " + in.Value + ")"
			}
			return "get(" + in.Key + ") -> " + out.Value
		},
		DescribeState: func(state interface{}) string { return state.(string) },
	}
}
