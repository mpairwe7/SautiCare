package asr

import (
	"testing"
	"time"
)

func FuzzWAVDuration(f *testing.F) {
	f.Add(SilentWAV(200 * time.Millisecond))
	f.Add([]byte("RIFF"))
	f.Add([]byte{})
	f.Fuzz(func(t *testing.T, b []byte) {
		d, err := WAVDuration(b)
		if err != nil {
			return
		}
		if d < 0 {
			t.Fatalf("negative duration %s", d)
		}
		_ = CheckLandmarkAudio(b)
	})
}

func FuzzCheckLanguage(f *testing.F) {
	f.Add("en")
	f.Add("lg")
	f.Add("auto")
	f.Add("")
	f.Fuzz(func(t *testing.T, language string) {
		err := CheckLanguage(language)
		if language == "en" || language == "lg" {
			if err != nil {
				t.Fatalf("CheckLanguage(%q) = %v", language, err)
			}
			return
		}
		if err == nil {
			t.Fatalf("CheckLanguage(%q) accepted", language)
		}
	})
}
