package webrtc

import "testing"

// frame4K monta um P-frame de ~250KB (tamanho medido em 4K a 35 Mbps) com AUD
// na frente, como o NVENC emite.
func frame4K() []byte {
	au := []byte{0, 0, 0, 1, 0x09, 0xf0, 0, 0, 0, 1, 0x41, 0x9a}
	payload := make([]byte, 250<<10)
	for i := range payload {
		payload[i] = byte(i%251) | 0x01 // sem 00 00 01 acidental
	}
	return append(au, payload...)
}

// Roda em todo frame no writer de vídeo (extractParameterSets + hasParameterSets).
func BenchmarkParameterSetScan4KPFrame(b *testing.B) {
	au := frame4K()
	b.SetBytes(int64(len(au)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if extractParameterSets(au) != nil || hasParameterSets(au) {
			b.Fatal("P-frame has no parameter sets")
		}
	}
}
