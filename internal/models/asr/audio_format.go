package asr

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/Tencent/WeKnora/internal/logger"
)

// ErrAudioPreparation marks a local media error that should not be retried
// as a failed provider request.
var ErrAudioPreparation = errors.New("audio preparation failed")

const (
	wavSampleRate     = 16000
	wavHeaderSize     = 44
	wavBytesPerSample = 2
	wavDataURIPrefix  = "data:audio/wav;base64,"
	maxDecodedWAVSize = 64 << 20
	audioToolTimeout  = 30 * time.Second
)

func audioDemuxer(ext string) string {
	switch ext {
	case "m4a":
		return "mov"
	case "ogg":
		return "ogg"
	case "webm":
		return "matroska"
	default:
		return ""
	}
}

// CheckWebMAudioSupport checks for the probe shipped with ffmpeg, used to
// distinguish a WebM recording from a video before indexing.
func CheckWebMAudioSupport() error {
	if _, err := exec.LookPath("ffprobe"); err != nil {
		return fmt.Errorf("%w: 服务端缺少 ffprobe，无法检查 WebM 录音。请上传 WAV 或 MP3，或联系管理员检查 ffmpeg 安装", ErrAudioPreparation)
	}
	return nil
}

func ValidateWebMAudio(ctx context.Context, audio []byte) error {
	if err := CheckWebMAudioSupport(); err != nil {
		return err
	}
	probeCtx, cancel := context.WithTimeout(ctx, audioToolTimeout)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, "ffprobe", "-v", "error", "-f", "matroska",
		"-protocol_whitelist", "pipe", "-show_entries", "stream=codec_type", "-of", "csv=p=0", "-i", "pipe:0")
	cmd.Stdin = bytes.NewReader(audio)
	streams, err := cmd.Output()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%w: 无法读取 WebM 录音，请重新录制或上传 WAV/MP3", ErrAudioPreparation)
	}
	video, hasAudio := false, false
	for _, stream := range strings.Fields(string(streams)) {
		video = video || stream == "video"
		hasAudio = hasAudio || stream == "audio"
	}
	if video {
		return fmt.Errorf("%w: 暂不支持上传含视频轨的 WebM 文件", ErrAudioPreparation)
	}
	if !hasAudio {
		return fmt.Errorf("%w: WebM 文件没有音频轨", ErrAudioPreparation)
	}
	return nil
}

func transcodeWAV(ctx context.Context, audio []byte, ext string, maxWAVBytes int) ([]byte, float64, error) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		return nil, 0, fmt.Errorf("%w: 服务端缺少 ffmpeg，无法将 %s 转成 WAV。请上传 WAV 或 MP3，或联系管理员安装 ffmpeg", ErrAudioPreparation, strings.ToUpper(ext))
	}
	// M4A can place metadata after its media data, so the decoder needs a
	// seekable input. This is independent of the stored original.
	input, err := os.CreateTemp("", "weknora-asr-*")
	if err != nil {
		return nil, 0, fmt.Errorf("prepare audio conversion: %w", err)
	}
	defer os.Remove(input.Name())
	_, writeErr := input.Write(audio)
	closeErr := input.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		return nil, 0, fmt.Errorf("prepare audio conversion: %w", err)
	}

	decodeCtx, cancel := context.WithTimeout(ctx, audioToolTimeout)
	defer cancel()
	maxPCMBytes := maxWAVBytes - wavHeaderSize
	if maxPCMBytes < wavBytesPerSample {
		return nil, 0, fmt.Errorf("%w: 音频转成 WAV 后超过识别模型大小限制，请缩短录音或上传 MP3", ErrAudioPreparation)
	}
	cmd := exec.CommandContext(decodeCtx, ffmpeg, "-nostdin", "-hide_banner", "-loglevel", "error", "-xerror",
		"-f", audioDemuxer(ext), "-protocol_whitelist", "file", "-i", input.Name(),
		"-map", "0:a:0", "-vn", "-ac", "1", "-ar", fmt.Sprint(wavSampleRate), "-c:a", "pcm_s16le", "-f", "s16le",
		"-fs", fmt.Sprint(maxPCMBytes+1), "pipe:1")
	pcm, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, 0, ctx.Err()
	}
	if err != nil || len(pcm) == 0 {
		logger.Warnf(ctx, "[ASR] ffmpeg could not decode %s audio: %v", ext, err)
		return nil, 0, fmt.Errorf("%w: 无法将 %s 音频解码为 WAV，请重新录制或上传 WAV/MP3", ErrAudioPreparation, strings.ToUpper(ext))
	}
	// ffmpeg can stop successfully at -fs. Refuse that partial recording
	// rather than sending it as though the original had been transcribed.
	if len(pcm) > maxPCMBytes {
		return nil, 0, fmt.Errorf("%w: 音频转成 WAV 后超过识别模型大小限制，请缩短录音或上传 MP3", ErrAudioPreparation)
	}

	// Wrap the decoded PCM in a WAV header with the exact lengths. A WAV
	// directly emitted to a non-seekable pipe has unknown RIFF/data lengths.
	wav := make([]byte, wavHeaderSize+len(pcm))
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1) // PCM
	binary.LittleEndian.PutUint16(wav[22:], 1) // mono
	binary.LittleEndian.PutUint32(wav[24:], wavSampleRate)
	binary.LittleEndian.PutUint32(wav[28:], wavSampleRate*wavBytesPerSample)
	binary.LittleEndian.PutUint16(wav[32:], wavBytesPerSample)
	binary.LittleEndian.PutUint16(wav[34:], wavBytesPerSample*8)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], uint32(len(pcm)))
	copy(wav[wavHeaderSize:], pcm)
	return wav, float64(len(pcm)) / (wavSampleRate * wavBytesPerSample), nil
}
