package raft

// StateType düğümün rolüdür.
type StateType int

const (
	StateFollower StateType = iota
	StateCandidate
	StateLeader
)

func (s StateType) String() string {
	switch s {
	case StateFollower:
		return "follower"
	case StateCandidate:
		return "candidate"
	case StateLeader:
		return "leader"
	}
	return "unknown"
}

// Status düğümün gözlemlenebilir anlık durumudur (yan etkisiz okuma).
type Status struct {
	ID, Term, Vote, Lead uint64
	State                StateType
}

// Rand seçim zaman aşımı rastgeleliğini dışarıdan enjekte eder (çekirdekte math/rand yok).
type Rand interface {
	Uint64N(n uint64) uint64
}
