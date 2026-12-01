package sim

// K16 ara-drain çökmesi: silahlı düğüm, kalıcı kısmı dolu ilk Ready'sinin seçilen
// noktasında ölür (Advance yok, gönderilmeyen mesajlar kaybolur).

// armWindowMs silahın ateşlenmesi için bekleme; dolarsa düğüm normal öldürülür.
const armWindowMs = 100

type armState struct {
	on    bool
	point int   // 0 Save öncesi, 1 Save sonrası/gönderim öncesi, 2 ilk k mesajdan sonra
	k     int   // point==2: yönlendirilecek mesaj sayısı
	down  int64 // ölümden sonra kapalı kalma süresi (faultRng'den, crash anında çekilmiş)
	gen   uint64
}

// killArmed silahlı düğümü öldürür ve dirilişini planlar.
func (s *Sim) killArmed(id uint64, note string) {
	down := s.armed[id-1].down
	s.killNote(id, note)
	s.push(event{at: s.now + down, kind: evRevive, node: id, gen: s.gen[id-1]})
}

// armTimeout silah 100 ms'de ateşlenmediyse düğümü normal öldürür (gen denetimli).
func (s *Sim) armTimeout(e event) error {
	a := s.armed[e.node-1]
	if !a.on || a.gen != e.gen || s.gen[e.node-1] != e.gen || s.nodes[e.node-1] == nil {
		return nil
	}
	if !s.faultsActive() {
		s.armed[e.node-1] = armState{}
		return nil
	}
	s.killArmed(e.node, "")
	return nil
}
