package voice

import (
	"bytes"
	"encoding/binary"
)

// KokoroPCMSampleRate/BitsPerSample/Channels describe the raw samples
// OpenRouter's Kokoro-82M endpoint returns for response_format "pcm" —
// confirmed live via a direct curl spike-test (Content-Type header came
// back "audio/pcm;rate=24000;channels=1"; 16-bit is the only depth that
// produces a plausible duration for a known-length raw response). These
// are fixed properties of that specific endpoint/model, not something a
// caller chooses.
const (
	KokoroPCMSampleRate    = 24000
	KokoroPCMBitsPerSample = 16
	KokoroPCMChannels      = 1
)

// WrapPCMAsWAV prepends a standard 44-byte WAV (RIFF/PCM) header to raw
// little-endian PCM samples, using Kokoro's fixed format above. A WAV
// header is just a fixed-size struct describing sample rate/depth/channel
// count plus the two sizes below — cheap to compute per call, which is
// what lets the same raw bytes be wrapped once per streamed chunk (for
// immediate browser playback) and again as one header over the full
// concatenated buffer (for the persisted file), with no re-encoding.
func WrapPCMAsWAV(pcm []byte) []byte {
	const (
		sampleRate    = KokoroPCMSampleRate
		bitsPerSample = KokoroPCMBitsPerSample
		channels      = KokoroPCMChannels
	)
	byteRate := sampleRate * channels * bitsPerSample / 8
	blockAlign := channels * bitsPerSample / 8
	dataLen := len(pcm)

	var buf bytes.Buffer
	buf.Grow(44 + dataLen)
	// AppendUint*, not binary.Write: writing to a bytes.Buffer cannot fail, and the append
	// form says so without an error return nobody can act on.
	u16 := func(v uint16) { buf.Write(binary.LittleEndian.AppendUint16(nil, v)) }
	u32 := func(v uint32) { buf.Write(binary.LittleEndian.AppendUint32(nil, v)) }
	buf.WriteString("RIFF")
	u32(uint32(36 + dataLen)) //nolint:gosec // G115: a TTS chunk is seconds of audio; a WAV's own length field caps at 4GiB
	buf.WriteString("WAVE")
	buf.WriteString("fmt ")
	u32(16) // fmt chunk size
	u16(1)  // PCM format
	u16(uint16(channels))
	u32(uint32(sampleRate))
	u32(uint32(byteRate))
	u16(uint16(blockAlign))
	u16(uint16(bitsPerSample))
	buf.WriteString("data")
	u32(uint32(dataLen)) //nolint:gosec // G115: a TTS chunk is seconds of audio; a WAV's own length field caps at 4GiB
	buf.Write(pcm)
	return buf.Bytes()
}
