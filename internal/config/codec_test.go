package config

import "testing"

func TestDetectCodecPicksNVENCOnlyWhenTheEncoderActuallyWorks(t *testing.T) {
	// Notebook AMD com o build "full" do FFmpeg: h264_nvenc está na lista de
	// encoders, mas o encode de teste falha. Tem de cair no libx264.
	got := detectCodec(func(encoder string) bool { return encoder != "h264_nvenc" })
	if got != CodecH264X264 {
		t.Fatalf("got %q, want libx264 fallback", got)
	}

	got = detectCodec(func(string) bool { return true })
	if got != CodecH264NVENC {
		t.Fatalf("got %q, want NVENC when it works", got)
	}
}

func TestForcedCodec(t *testing.T) {
	for in, want := range map[string]string{
		"nvenc":      CodecH264NVENC,
		"H264_NVENC": CodecH264NVENC,
		"x264":       CodecH264X264,
		"cpu":        CodecH264X264,
		"amf":        "",
		"":           "",
	} {
		if got := forcedCodec(in); got != want {
			t.Errorf("forcedCodec(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeMapsUnsupportedEncodersToDetection(t *testing.T) {
	// Configs salvas por versões antigas podem ter h264_amf/h264_qsv; a captura
	// não sabe montar esses encoders, então viram detecção automática.
	for _, codec := range []string{"h264_amf", "h264_qsv", "h264", "auto", ""} {
		got := StreamConfig{Codec: codec}.Normalize().Codec
		if got != DetectCodec() {
			t.Errorf("Normalize(codec=%q) = %q, want detected %q", codec, got, DetectCodec())
		}
	}
}

func TestNormalizeClampsBitrateAndDisplay(t *testing.T) {
	got := StreamConfig{Bitrate: 10, Display: 99}.Normalize()
	if got.Bitrate != MinBitrateKbps || got.Display != MaxDisplayIndex {
		t.Fatalf("got bitrate=%d display=%d", got.Bitrate, got.Display)
	}
	got = StreamConfig{Bitrate: 1 << 30, Display: -1}.Normalize()
	if got.Bitrate != MaxBitrateKbps || got.Display != 0 {
		t.Fatalf("got bitrate=%d display=%d", got.Bitrate, got.Display)
	}
}
