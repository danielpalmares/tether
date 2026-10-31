package webrtc

import (
	"bytes"
	"testing"
)

func TestForEachNALHandlesThreeAndFourByteStartCodes(t *testing.T) {
	sps := []byte{0x67, 0x42, 0xc0, 0x2a}
	pps := []byte{0x68, 0xce}
	idr := []byte{0x65, 0x88, 0x84}
	au := append(append(append([]byte{0, 0, 0, 1}, sps...), append([]byte{0, 0, 1}, pps...)...), append([]byte{0, 0, 0, 1}, idr...)...)

	var types []byte
	var nals [][]byte
	forEachNAL(au, func(nalType byte, nal []byte) bool {
		types = append(types, nalType)
		nals = append(nals, nal)
		return true
	})
	if !bytes.Equal(types, []byte{nalTypeSPS, nalTypePPS, nalTypeIDR}) {
		t.Fatalf("NAL types = %v", types)
	}
	// O zero inicial do start code de 4 bytes do IDR pertence ao IDR, não ao PPS.
	if want := append([]byte{0, 0, 1}, pps...); !bytes.Equal(nals[1], want) {
		t.Fatalf("PPS = % x, want % x", nals[1], want)
	}
}

func TestParameterSetScanStopsAtFirstSlice(t *testing.T) {
	// Um SPS "falso" dentro dos dados da slice não pode ser lido como parâmetro.
	au := []byte{0, 0, 0, 1, 0x65, 0x88, 0, 0, 1, 0x67, 0x00}
	if hasParameterSets(au) || len(extractParameterSets(au)) != 0 {
		t.Fatal("scan must stop at the first VCL NAL")
	}
}

func TestExtractParameterSetsKeepsOrderAndSkipsSlices(t *testing.T) {
	au := []byte{
		0, 0, 0, 1, 0x09, 0xf0, // AUD
		0, 0, 0, 1, 0x67, 0x42, // SPS
		0, 0, 0, 1, 0x68, 0xce, // PPS
		0, 0, 0, 1, 0x65, 0x88, // IDR
	}
	got := extractParameterSets(au)
	want := []byte{0, 0, 0, 1, 0x67, 0x42, 0, 0, 0, 1, 0x68, 0xce}
	if !bytes.Equal(got, want) {
		t.Fatalf("got % x, want % x", got, want)
	}
	if !hasParameterSets(au) {
		t.Fatal("hasParameterSets should see the SPS")
	}
	if hasParameterSets([]byte{0, 0, 0, 1, 0x41, 0x9a}) {
		t.Fatal("a P-frame has no parameter sets")
	}
}

func TestForEachNALIgnoresTruncatedInput(t *testing.T) {
	for _, au := range [][]byte{nil, {0, 0, 1}, {0, 0, 0, 1}} {
		forEachNAL(au, func(byte, []byte) bool {
			t.Fatalf("no NAL expected in % x", au)
			return false
		})
	}
}
