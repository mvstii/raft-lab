---
name: self-improving
description: Kullanıcı seni düzelttiğinde ("hayır/yanlış/öyle değil") veya aynı hata 2. kez oluştuğunda çağır; kök nedeni 1 cümlelik kurala çevirip kanca/test/MEMORY.md'ye yerleştirir.
---
# SELF-IMPROVING LOOP PROTOKOLÜ (MADDE 25)

Eğer bir derleme hatası 2 kereden fazla tekrarlandıysa veya kullanıcı senin yazdığın bir kodu/yaklaşımı düzelttiyse:
1. Hatanın kök nedenini 1 cümlelik net bir "YASAK / KURAL" haline getir.
2. Bu kuralı `MEMORY.md` dosyasının `Öğrenilen Dersler` bölümüne ekle (KV Cache bozulmaması için oturum ortasında `CLAUDE.md` dosyasına dokunma, oturum sonunda konsolide et).
