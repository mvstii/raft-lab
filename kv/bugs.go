package kv

// Bugs bilerek enjekte edilen KV hatalarının bit maskesidir (K42). Sıfır = doğru.
type Bugs uint32

const (
	// BugNoDedup Apply oturum (client, seq) denetimini atlar: yeniden deneme iki kez uygulanır.
	BugNoDedup Bugs = 1 << iota
)

// BugNames isim → bayrak tablosu (sıralı dilim; hunt/CLI için).
var BugNames = []struct {
	Name string
	Bug  Bugs
}{
	{"kv-no-dedup", BugNoDedup},
}
