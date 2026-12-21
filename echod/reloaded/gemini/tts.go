package gemini

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"
	"strings"
)

// SetTTSFallback sets the TTS model tried once when the TTS model is out of
// quota or unknown to the API before it delivered any audio. "" (or the TTS
// model itself) means no fallback. Call it before the first use.
func (c *Client) SetTTSFallback(model string) { c.ttsFallback = model }

// Speak turns text into speech with the TTS model and returns mono 16-bit
// samples and their sample rate: SpeakStream's chunks, collected.
func (c *Client) Speak(ctx context.Context, text string) (pcm []int16, rate int, err error) {
	err = c.SpeakStream(ctx, text, func(p []int16, r int) error {
		if rate != 0 && r != rate {
			return fmt.Errorf("gemini: tts chunks change their rate from %d to %d", rate, r)
		}
		rate = r
		pcm = append(pcm, p...)
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	return pcm, rate, nil
}

// SpeakStream turns text into speech with the TTS model and hands the audio
// to chunk, in order, as it arrives: mono 16-bit samples and their rate. The
// reply's mime type decides the decoding: raw little-endian PCM (audio/L16,
// rate from the rate parameter) or a WAV file. An error from chunk aborts the
// stream and is returned. The text is sent bare: the TTS models read any
// instruction in front of it aloud.
//
// Errors are classified as for Generate; a stream without any audio is
// ErrEmpty. When the TTS model fails with ErrQuota or as unknown/unsupported
// before any chunk was delivered, the fallback model (SetTTSFallback) is
// tried once.
func (c *Client) SpeakStream(ctx context.Context, text string, chunk func(pcm []int16, rate int) error) error {
	delivered := false
	deliver := func(p []int16, r int) error {
		delivered = true
		return chunk(p, r)
	}
	err := c.speakStream(ctx, c.ttsModel, text, deliver)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		if cerr := ctx.Err(); cerr != nil {
			// The caller gave up while the error was on its way: report that.
			return fmt.Errorf("gemini: request aborted: %w (%v)", cerr, err)
		}
	}
	if err == nil || delivered || ctx.Err() != nil || c.ttsFallback == "" || c.ttsFallback == c.ttsModel {
		return err
	}
	if !errors.Is(err, ErrQuota) && !modelMissing(err) {
		return err
	}
	slog.Warn("gemini: tts model failed, trying the fallback", "model", c.ttsModel, "fallback", c.ttsFallback, "err", err)
	return c.speakStream(ctx, c.ttsFallback, text, deliver)
}

// speakStream is one streamGenerateContent request to model.
func (c *Client) speakStream(ctx context.Context, model, text string, chunk func([]int16, int) error) error {
	body, err := json.Marshal(map[string]any{
		"contents": []any{map[string]any{"parts": []any{map[string]any{"text": text}}}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]any{"voiceName": c.voice}}},
		},
	})
	if err != nil {
		return fmt.Errorf("gemini: encode tts request: %w", err)
	}
	resp, err := c.send(ctx, model, "streamGenerateContent?alt=sse", body)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxStatusBody))
		if err != nil {
			return c.transportErr(ctx, err)
		}
		return c.statusErr(resp.StatusCode, data)
	}

	var st streamState
	rd := bufio.NewReader(resp.Body)
	var data []byte // data lines of the event being read
	var line []byte
	for {
		var rerr error
		line, rerr = readLine(rd, line[:0], maxSSEEvent-len(data))
		if rerr == errEventTooLarge {
			return fmt.Errorf("%w: tts event larger than %d bytes", ErrUnavailable, maxSSEEvent)
		}
		if rerr != nil && rerr != io.EOF {
			return c.transportErr(ctx, rerr)
		}
		line = bytes.TrimRight(line, "\r\n")
		switch {
		case len(line) == 0:
			// A blank line (or the end of the stream) ends the event.
			if len(data) > 0 {
				if err := c.event(ctx, data, &st, chunk); err != nil {
					return err
				}
				data = data[:0]
			}
		case line[0] == ':':
			// comment
		case bytes.HasPrefix(line, []byte("data:")):
			v := bytes.TrimPrefix(line[5:], []byte(" "))
			if len(data)+1+len(v) > maxSSEEvent {
				return fmt.Errorf("%w: tts event larger than %d bytes", ErrUnavailable, maxSSEEvent)
			}
			if len(data) > 0 {
				data = append(data, '\n')
			}
			data = append(data, v...)
		}
		if rerr == io.EOF {
			if len(data) > 0 {
				if err := c.event(ctx, data, &st, chunk); err != nil {
					return err
				}
			}
			break
		}
	}
	if st.chunks == 0 {
		return fmt.Errorf("%w: tts stream without audio (finishReason=%s, blockReason=%s)", ErrEmpty, st.finish, st.block)
	}
	return nil
}

// streamState is what a stream told so far.
type streamState struct {
	chunks        int
	finish, block string
}

type wireStreamEvent struct {
	Candidates []struct {
		Content struct {
			Parts []struct {
				InlineData *wireInline `json:"inlineData"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason string `json:"finishReason"`
	} `json:"candidates"`
	PromptFeedback struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	Error *struct {
		Code    int    `json:"code"`
		Status  string `json:"status"`
		Message string `json:"message"`
	} `json:"error"`
}

// event handles one SSE event's data: every audio part goes to chunk.
func (c *Client) event(ctx context.Context, data []byte, st *streamState, chunk func([]int16, int) error) error {
	var ev wireStreamEvent
	if err := json.Unmarshal(data, &ev); err != nil {
		return fmt.Errorf("gemini: bad tts event: %w", err)
	}
	if e := ev.Error; e != nil {
		msg := c.snippet([]byte(e.Status + " " + e.Message))
		switch {
		case e.Code == http.StatusTooManyRequests || e.Status == "RESOURCE_EXHAUSTED" || QuotaMessage(e.Message):
			return fmt.Errorf("%w: %s%s", ErrQuota, quotaDetail(data), msg)
		case e.Code >= 500:
			return fmt.Errorf("%w: status %d: %s", ErrUnavailable, e.Code, msg)
		default:
			return &statusError{code: e.Code, msg: msg, body: strings.ToLower(e.Message)}
		}
	}
	if b := ev.PromptFeedback.BlockReason; b != "" {
		st.block = b
	}
	for _, cand := range ev.Candidates {
		if cand.FinishReason != "" {
			st.finish = cand.FinishReason
		}
		for _, p := range cand.Content.Parts {
			if p.InlineData == nil {
				continue
			}
			raw, err := base64.StdEncoding.DecodeString(p.InlineData.Data)
			if err != nil {
				return fmt.Errorf("gemini: bad tts audio data: %w", err)
			}
			pcm, rate, err := decodeAudio(p.InlineData.MimeType, raw)
			if err != nil {
				return err
			}
			if len(pcm) == 0 {
				continue
			}
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("gemini: request aborted: %w", err)
			}
			st.chunks++
			if err := chunk(pcm, rate); err != nil {
				return err
			}
		}
	}
	return nil
}

func decodeAudio(mimeType string, raw []byte) ([]int16, int, error) {
	mt, params, err := mime.ParseMediaType(mimeType)
	if err != nil {
		return nil, 0, fmt.Errorf("gemini: bad audio mime type %q: %w", mimeType, err)
	}
	switch strings.ToLower(mt) {
	case "audio/l16":
		rate, err := strconv.Atoi(params["rate"])
		if err != nil || rate <= 0 {
			return nil, 0, fmt.Errorf("gemini: audio mime type %q has no valid rate", mimeType)
		}
		if ch := params["channels"]; ch != "" && ch != "1" {
			return nil, 0, fmt.Errorf("gemini: unsupported channel count in %q", mimeType)
		}
		return pcmFromBytes(raw), rate, nil
	case "audio/wav", "audio/wave", "audio/x-wav":
		return decodeWAV(raw)
	}
	return nil, 0, fmt.Errorf("gemini: unsupported audio mime type %q", mimeType)
}

func pcmFromBytes(b []byte) []int16 {
	out := make([]int16, len(b)/2)
	for i := range out {
		out[i] = int16(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return out
}

// decodeWAV reads a RIFF/WAVE file holding 16-bit mono PCM.
func decodeWAV(b []byte) ([]int16, int, error) {
	if len(b) < 12 || string(b[0:4]) != "RIFF" || string(b[8:12]) != "WAVE" {
		return nil, 0, errors.New("gemini: audio is not a WAV file")
	}
	rate := 0
	for off := 12; off+8 <= len(b); {
		id := string(b[off : off+4])
		size := int(binary.LittleEndian.Uint32(b[off+4:]))
		body := off + 8
		end := body + size
		if size < 0 || end > len(b) || end < body {
			end = len(b) // streaming writers leave the size unset or too large
		}
		switch id {
		case "fmt ":
			if end-body < 16 {
				return nil, 0, errors.New("gemini: short WAV fmt chunk")
			}
			format := binary.LittleEndian.Uint16(b[body:])
			channels := binary.LittleEndian.Uint16(b[body+2:])
			rate = int(binary.LittleEndian.Uint32(b[body+4:]))
			bits := binary.LittleEndian.Uint16(b[body+14:])
			if format != 1 || channels != 1 || bits != 16 || rate <= 0 {
				return nil, 0, fmt.Errorf("gemini: unsupported WAV (format %d, %d channels, %d bits)", format, channels, bits)
			}
		case "data":
			if rate == 0 {
				return nil, 0, errors.New("gemini: WAV data before fmt chunk")
			}
			return pcmFromBytes(b[body:end]), rate, nil
		}
		off = end + size&1
	}
	return nil, 0, errors.New("gemini: WAV without data chunk")
}

// maxSSEEvent caps the data of one SSE event (and so one line); a stream
// that sends more is treated as broken. A variable for the tests.
var maxSSEEvent = 8 << 20

var errEventTooLarge = errors.New("sse line too large")

// readLine appends the next line (with its newline, if any) to buf, reading
// at most limit bytes of it; a longer line is errEventTooLarge.
func readLine(rd *bufio.Reader, buf []byte, limit int) ([]byte, error) {
	for {
		part, err := rd.ReadSlice('\n')
		if len(buf)+len(part) > limit+8 { // +8: "data: " and the line end are not data
			return buf, errEventTooLarge
		}
		buf = append(buf, part...)
		if err != bufio.ErrBufferFull {
			return buf, err
		}
	}
}
