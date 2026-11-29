// Package raft: Raft çekirdeği. Hiçbir I/O yapmaz (saat, ağ, dosya, goroutine yok).
// Zaman Tick() ile, mesajlar Step() ile girer; her şey Ready() ile çıkar.
//
// Goroutine-güvenli DEĞİLDİR: çağıran tüm çağrıları seri yapar (sürücü sim/raftd işidir).
// Ready yan etkisizdir; işlenince tam bir Ready→Advance çifti ile onaylanır.
package raft
