package asr

import (
	"encoding/binary"
	"errors"
	"fmt"
	"time"
)

// MaxLandmarkAudio is the longest spoken landmark the sidecar accepts.
const MaxLandmarkAudio = 8 * time.Second

// ErrLanguage reports a missing or automatic language tag.
var ErrLanguage = errors.New("asr: language must be en or lg; auto-detect is refused")

// CheckLanguage refuses empty, auto, and any language other than en or lg.
func CheckLanguage(language string) error {
	switch language {
	case "en", "lg":
		return nil
	default:
		return ErrLanguage
	}
}

// WAVDuration returns the playback duration of a PCM WAVE buffer.
func WAVDuration(b []byte) (time.Duration, error) {
	if len(b) < 44 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return 0, errors.New("asr: audio must be a WAVE file")
	}
	off := 12
	var rate, bits, ch uint32
	var dataBytes int
	for off+8 <= len(b) {
		id := string(b[off : off+4])
		n := int(binary.LittleEndian.Uint32(b[off+4 : off+8]))
		off += 8
		if n < 0 || off+n > len(b) {
			return 0, errors.New("asr: truncated WAVE chunk")
		}
		switch id {
		case "fmt ":
			if n < 16 {
				return 0, errors.New("asr: short WAVE fmt")
			}
			ch = uint32(binary.LittleEndian.Uint16(b[off+2 : off+4]))
			rate = binary.LittleEndian.Uint32(b[off+4 : off+8])
			bits = uint32(binary.LittleEndian.Uint16(b[off+14 : off+16]))
		case "data":
			dataBytes = n
		}
		off += n
		if n%2 == 1 {
			off++
		}
	}
	if rate == 0 || ch == 0 || bits == 0 || dataBytes == 0 {
		return 0, errors.New("asr: WAVE missing fmt or data")
	}
	bytesPerSec := rate * ch * bits / 8
	if bytesPerSec == 0 {
		return 0, errors.New("asr: WAVE byte rate is zero")
	}
	return time.Duration(dataBytes) * time.Second / time.Duration(bytesPerSec), nil
}

// CheckLandmarkAudio refuses non-WAVE, empty, and over-long landmark clips.
func CheckLandmarkAudio(b []byte) error {
	d, err := WAVDuration(b)
	if err != nil {
		return err
	}
	if d > MaxLandmarkAudio {
		return fmt.Errorf("asr: landmark audio %s exceeds %s", d, MaxLandmarkAudio)
	}
	return nil
}

// SilentWAV builds a mono 16-bit PCM WAVE of the given duration at 16 kHz.
func SilentWAV(d time.Duration) []byte {
	if d <= 0 {
		d = 200 * time.Millisecond
	}
	const rate = 16000
	n := int(d.Seconds() * rate)
	if n < 1 {
		n = 1
	}
	dataBytes := n * 2
	buf := make([]byte, 44+dataBytes)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], uint32(36+dataBytes))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], rate)
	binary.LittleEndian.PutUint32(buf[28:32], rate*2)
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], uint32(dataBytes))
	return buf
}
