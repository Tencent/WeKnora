package asr

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRestrictedAdaptersTranscodeRealRecordingsToWAV(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed to encode and decode the audio fixtures")
	}
	// Use real container and codec pairs, including an M4A with trailing moov.
	for _, tc := range []struct {
		ext, codec string
	}{
		{"m4a", "aac"},
		{"ogg", "libopus"},
		{"webm", "libopus"},
	} {
		t.Run(tc.ext, func(t *testing.T) {
			inputPath := filepath.Join(t.TempDir(), "recording."+tc.ext)
			output, err := exec.Command(ffmpeg, "-v", "error", "-i", "../../assets/asr_test.wav",
				"-c:a", tc.codec, inputPath).CombinedOutput()
			require.NoError(t, err, "%s", output)
			audio, err := os.ReadFile(inputPath)
			require.NoError(t, err)
			before := append([]byte(nil), audio...)
			referencePCM, err := exec.Command(ffmpeg, "-v", "error", "-i", inputPath,
				"-ac", "1", "-ar", "16000", "-f", "s16le", "pipe:1").Output()
			require.NoError(t, err)
			if tc.ext == "webm" {
				if _, err := exec.LookPath("ffprobe"); err == nil {
					require.NoError(t, ValidateWebMAudio(context.Background(), audio))
				}
			}

			for _, vendor := range []struct {
				id, model, path string
			}{
				{"zhipu", "glm-asr-2512", "/v1/audio/transcriptions"},
				{"mimo", "mimo-v2.5-asr", "/v1/chat/completions"},
			} {
				t.Run(vendor.id, func(t *testing.T) {
					url, got, calls := upstream(t)
					adapter, err := NewASR(&Config{Provider: vendor.id, BaseURL: url + "/v1", ModelName: vendor.model})
					require.NoError(t, err)
					result, err := adapter.Transcribe(context.Background(), audio, "meeting."+tc.ext)
					require.NoError(t, err)
					require.EqualValues(t, 1, calls.Load())
					require.Equal(t, vendor.path, got.path)
					require.Equal(t, "hello", result.Text)
					require.Equal(t, before, audio, "transcoding must leave the original bytes intact")

					wav := got.fileData
					if vendor.id == "mimo" {
						messages := got.body["messages"].([]any)
						content := messages[0].(map[string]any)["content"].([]any)
						uri := content[0].(map[string]any)["input_audio"].(map[string]any)["data"].(string)
						payload, ok := strings.CutPrefix(uri, wavDataURIPrefix)
						require.True(t, ok)
						wav, err = base64.StdEncoding.DecodeString(payload)
						require.NoError(t, err)
					} else {
						require.Equal(t, "meeting.wav", got.fileName)
					}
					require.Greater(t, len(wav), wavHeaderSize)
					require.Equal(t, "RIFF", string(wav[:4]))
					require.Equal(t, "WAVE", string(wav[8:12]))
					require.EqualValues(t, len(wav)-8, binary.LittleEndian.Uint32(wav[4:]))
					require.EqualValues(t, 16000, binary.LittleEndian.Uint32(wav[24:]))
					require.EqualValues(t, len(wav)-wavHeaderSize, binary.LittleEndian.Uint32(wav[40:]))
					require.InDelta(t, float64(len(referencePCM))/32000, result.Duration, .001, "preserve the recording duration")
				})
			}

			t.Run("already accepted by OpenAI", func(t *testing.T) {
				url, got, _ := upstream(t)
				adapter, err := NewASR(&Config{Provider: "openai", BaseURL: url + "/v1", ModelName: "whisper-1"})
				require.NoError(t, err)
				_, err = adapter.Transcribe(context.Background(), audio, "meeting."+tc.ext)
				require.NoError(t, err)
				require.Equal(t, "meeting."+tc.ext, got.fileName)
				require.Equal(t, before, got.fileData)
			})
		})
	}
}

func TestMissingDecoderRefusesConversionBeforeUpload(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	url, got, calls := upstream(t)
	adapter, err := NewASR(&Config{Provider: "zhipu", BaseURL: url + "/v1", ModelName: "glm-asr-2512"})
	require.NoError(t, err)
	_, err = adapter.Transcribe(context.Background(), []byte("audio"), "meeting.m4a")
	require.ErrorIs(t, err, ErrAudioPreparation)
	require.ErrorContains(t, err, "缺少 ffmpeg")
	require.Zero(t, calls.Load())
	require.ErrorContains(t, CheckWebMAudioSupport(), "缺少 ffprobe")

	_, err = adapter.Transcribe(context.Background(), []byte("RIFF"), "meeting.wav")
	require.NoError(t, err)
	require.Equal(t, "meeting.wav", got.fileName)
}

func TestConversionRejectsCorruptOrOversizedAudioBeforeUpload(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the audio fixture")
	}
	inputPath := filepath.Join(t.TempDir(), "recording.m4a")
	output, err := exec.Command(ffmpeg, "-v", "error", "-i", "../../assets/asr_test.wav",
		"-c:a", "aac", inputPath).CombinedOutput()
	require.NoError(t, err, "%s", output)
	audio, err := os.ReadFile(inputPath)
	require.NoError(t, err)

	url, _, calls := upstream(t)
	adapter, err := newASR(&Config{Provider: "zhipu", BaseURL: url + "/v1", ModelName: "glm-asr-2512"})
	require.NoError(t, err)
	_, err = adapter.Transcribe(context.Background(), []byte("invalid AAC container"), "broken.m4a")
	require.ErrorIs(t, err, ErrAudioPreparation)
	require.ErrorContains(t, err, "无法将 M4A 音频解码为 WAV")

	adapter.(*protocolASR).settings.MaxFileBytes = 4096
	_, err = adapter.Transcribe(context.Background(), audio, "meeting.m4a")
	require.ErrorIs(t, err, ErrAudioPreparation)
	require.ErrorContains(t, err, "超过识别模型大小限制")
	require.Zero(t, calls.Load())
}

func TestWebMVideoIsRejectedBeforeIndexing(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is needed for the video fixture")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe is needed to inspect the video fixture")
	}
	fixture := filepath.Join(t.TempDir(), "video.webm")
	output, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "color=size=32x32:rate=4",
		"-i", "../../assets/asr_test.wav", "-t", "1", "-c:v", "libvpx", "-c:a", "libopus", fixture).CombinedOutput()
	require.NoError(t, err, "%s", output)
	audio, err := os.ReadFile(fixture)
	require.NoError(t, err)
	err = ValidateWebMAudio(context.Background(), audio)
	require.ErrorIs(t, err, ErrAudioPreparation)
	require.ErrorContains(t, err, "含视频轨")
}
