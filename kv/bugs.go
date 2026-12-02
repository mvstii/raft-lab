package kv

// Bugs bilerek enjekte edilen KV hatalarının bit maskesidir (K42). Sıfır = doğru.
type Bugs uint32

const (
	// BugNoDedup Apply oturum (client, seq) denetimini atlar: yeniden deneme iki kez uygulanır.
	BugNoDedup Bugs = 1 << iota
	// BugLocalRead lider sanan düğüm Get'i log'a yazmadan yerel durumdan yanıtlar (sim/kvclient.go
	// okur; kv.Store bu bayrağı kullanmaz): bölünmede eski okuma.
	BugLocalRead
)

// AllBugs tüm KV bayrakları açık.
const AllBugs = BugNoDedup | BugLocalRead

// BugByName adı bite çevirir; bilinmeyen ad için ok=false.
func BugByName(name string) (Bugs, bool) {
	for _, b := range BugNames {
		if b.Name == name {
			return b.Bug, true
		}
	}
	return 0, false
}

// BugNames isim → bayrak tablosu (sıralı dilim; hunt/CLI için).
var BugNames = []struct {
	Name string
	Bug  Bugs
}{
	{"kv-no-dedup", BugNoDedup},
	{"kv-local-read", BugLocalRead},
}
