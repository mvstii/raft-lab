package raft

// Bugs klasik Raft hatalarını açan bit maskesidir (K30). Sıfır değer = doğru Raft;
// bayraklar yalnız hata avı (sim) içindir ve hiçbir RNG çekmez.
type Bugs uint64

const (
	// BugCommitOldTerm lider term'i dışındaki girdiyi sayımla commit eder (§5.4.2, Şekil 8).
	BugCommitOldTerm Bugs = 1 << iota
	// BugVoteNotPersisted Ready.HardState.Vote=0 yayar; bellek oyu tutar (oy kaydetmeme).
	BugVoteNotPersisted
	// BugVoteNoUpToDate oy verirken log güncelliği denetimini atlar (§5.4.1).
	BugVoteNoUpToDate
	// BugStaleSnapshot snap.Index ≤ commit koruması olmadan eski/çift InstallSnapshot'ı kurar.
	BugStaleSnapshot
	// BugSnapIndexShift InstallSnapshot yanıtında Index: snap.Index+1 döner.
	BugSnapIndexShift
	// BugReadNoQuorum ReadIndex'i çoğunluk ackı beklemeden yayınlar (§6.4; bayat okuma).
	BugReadNoQuorum
)

// BugNames bayrak adı ↔ bit tablosu (sabit sıra; hunt çıktısı bu sıradadır).
var BugNames = []struct {
	Name string
	Bit  Bugs
}{
	{"commit-old-term", BugCommitOldTerm},
	{"vote-not-persisted", BugVoteNotPersisted},
	{"vote-no-uptodate", BugVoteNoUpToDate},
	{"stale-snapshot", BugStaleSnapshot},
	{"snap-index-shift", BugSnapIndexShift},
	{"read-no-quorum", BugReadNoQuorum},
}

// AllBugs tüm bayraklar açık.
const AllBugs = BugCommitOldTerm | BugVoteNotPersisted | BugVoteNoUpToDate | BugStaleSnapshot | BugSnapIndexShift |
	BugReadNoQuorum

// BugByName adı bite çevirir; bilinmeyen ad için ok=false.
func BugByName(name string) (Bugs, bool) {
	for _, b := range BugNames {
		if b.Name == name {
			return b.Bit, true
		}
	}
	return 0, false
}

// Has b içinde f'nin tüm bitleri açık mı.
func (b Bugs) Has(f Bugs) bool { return b&f == f }
