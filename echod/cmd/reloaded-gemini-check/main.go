// Command reloaded-gemini-check verifies on the real API key that Gemini
// text-to-speech, German audio input and function calling work (plan 1, task 5).
// It uses only the standard library and never prints the API key or the
// openHAB token. Run from the repository root.
package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const base = "https://generativelanguage.googleapis.com/v1beta/"

const systemInstruction = "Antworte immer auf Deutsch, kurz, in ein bis zwei Sätzen. " +
	"Rufe zuerst heard mit dem wörtlich Gehörten auf. Schalte nur Items aus der Liste. " +
	"Ist nicht eindeutig, welches gemeint ist, oder hast du etwas nicht sicher verstanden, " +
	"schalte nichts und frage kurz nach."

const defaultItemLine = "Licht_Wohnzimmer | Wohnzimmer Licht | Switch | Wohnzimmer"

type cfg struct {
	Gemini struct {
		APIKey   string `json:"api_key"`
		Model    string `json:"model"`
		TTSModel string `json:"tts_model"`
		TTSVoice string `json:"tts_voice"`
	} `json:"gemini"`
	OpenHAB struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	} `json:"openhab"`
}

func main() {
	cfgPath := flag.String("config", "local/config.json", "config file")
	model := flag.String("model", "", "generation model (default from config)")
	ttsModel := flag.String("tts-model", "", "tts model (default from config)")
	voice := flag.String("voice", "", "tts voice (default from config)")
	wavPath := flag.String("wav", "local/sample.wav", "where to write the TTS sample")
	listModels := flag.Bool("list-models", false, "list available models and exit")
	full := flag.Bool("openhab", false, "also send the full openHAB item list once")
	skipTTS := flag.Bool("skip-tts", false, "reuse existing -wav instead of calling TTS")
	flag.Parse()

	var c cfg
	b, err := os.ReadFile(*cfgPath)
	check(err)
	check(json.Unmarshal(b, &c))
	if c.Gemini.APIKey == "" {
		fatal("gemini.api_key missing")
	}
	pick := func(flagV, cfgV, def string) string {
		if flagV != "" {
			return flagV
		}
		if cfgV != "" {
			return cfgV
		}
		return def
	}
	*model = pick(*model, c.Gemini.Model, "gemini-2.5-flash")
	*ttsModel = pick(*ttsModel, c.Gemini.TTSModel, "gemini-2.5-flash-preview-tts")
	*voice = pick(*voice, c.Gemini.TTSVoice, "Kore")
	key := c.Gemini.APIKey

	if *listModels {
		_, body, _ := call(key, http.MethodGet, base+"models?pageSize=200", nil)
		var r struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
		}
		check(json.Unmarshal(body, &r))
		for _, m := range r.Models {
			fmt.Println(m.Name, m.Methods)
		}
		return
	}

	var pcm24 []byte
	if *skipTTS {
		w, err := os.ReadFile(*wavPath)
		check(err)
		pcm24 = w[44:]
	} else {
		pcm24 = tts(key, *ttsModel, *voice, *wavPath)
	}
	wav16 := wavBytes(resample(pcm24, 24000, 16000), 16000)

	items := defaultItemLine
	fmt.Println("== step 2: audio in + function calling, one item")
	resp := audioCall(key, *model, wav16, items)
	report(resp)

	if *full {
		list, n := openhabList(c.OpenHAB.URL, c.OpenHAB.Token)
		fmt.Printf("== openHAB items with label (non-Group): %d, item list: %d characters\n", n, len([]rune(list)))
		fmt.Println("== step 2b: same audio with the full item list")
		report(audioCall(key, *model, wav16, list+"\n"+defaultItemLine))
	}
}

func tts(key, model, voice, wavPath string) []byte {
	req := map[string]any{
		"contents": []any{map[string]any{"parts": []any{map[string]any{"text": "Schalte bitte das Licht im Wohnzimmer ein."}}}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"AUDIO"},
			"speechConfig": map[string]any{"voiceConfig": map[string]any{
				"prebuiltVoiceConfig": map[string]any{"voiceName": voice}}},
		},
	}
	fmt.Printf("== step 1: TTS model=%s voice=%s\n", model, voice)
	d, body, hdr := call(key, http.MethodPost, base+"models/"+model+":generateContent", req)
	fmt.Println("tts latency ms:", d.Milliseconds())
	printLimitHeaders(hdr)
	var r struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					InlineData struct {
						MimeType string `json:"mimeType"`
						Data     string `json:"data"`
					} `json:"inlineData"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	check(json.Unmarshal(body, &r))
	if len(r.Candidates) == 0 || len(r.Candidates[0].Content.Parts) == 0 {
		fatal("tts: no audio part in response")
	}
	id := r.Candidates[0].Content.Parts[0].InlineData
	fmt.Println("tts mimeType:", id.MimeType)
	pcm, err := base64.StdEncoding.DecodeString(id.Data)
	check(err)
	fmt.Printf("tts pcm bytes: %d (%.2f s at 24 kHz s16le mono)\n", len(pcm), float64(len(pcm))/48000)
	check(os.WriteFile(wavPath, wavBytes(pcm, 24000), 0o600))
	fmt.Println("wrote", wavPath)
	return pcm
}

func audioCall(key, model string, wav []byte, itemList string) []byte {
	req := map[string]any{
		"systemInstruction": map[string]any{"parts": []any{map[string]any{
			"text": systemInstruction + "\nItems (Name | Label | Typ | Gruppen):\n" + itemList}}},
		"contents": []any{map[string]any{"role": "user", "parts": []any{
			map[string]any{"inlineData": map[string]any{"mimeType": "audio/wav", "data": base64.StdEncoding.EncodeToString(wav)}},
		}}},
		"tools": []any{map[string]any{"functionDeclarations": []any{
			map[string]any{"name": "heard", "description": "Das wörtlich Gehörte.",
				"parameters": obj(map[string]any{"text": str("Wörtlich gehörter Text")}, "text")},
			map[string]any{"name": "send_command", "description": "Schaltet ein openHAB-Item.",
				"parameters": obj(map[string]any{"item": str("Item-Name aus der Liste"), "command": str("z. B. ON, OFF, Zahl")}, "item", "command")},
		}}},
	}
	d, body, hdr := call(key, http.MethodPost, base+"models/"+model+":generateContent", req)
	fmt.Println("audio call latency ms:", d.Milliseconds())
	printLimitHeaders(hdr)
	return body
}

func obj(props map[string]any, required ...string) map[string]any {
	return map[string]any{"type": "OBJECT", "properties": props, "required": required}
}
func str(desc string) map[string]any { return map[string]any{"type": "STRING", "description": desc} }

func report(body []byte) {
	var r struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text         string `json:"text"`
					FunctionCall *struct {
						Name string         `json:"name"`
						Args map[string]any `json:"args"`
					} `json:"functionCall"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
		Usage map[string]any `json:"usageMetadata"`
	}
	check(json.Unmarshal(body, &r))
	for _, cand := range r.Candidates {
		for _, p := range cand.Content.Parts {
			if p.FunctionCall != nil {
				a, _ := json.Marshal(p.FunctionCall.Args)
				fmt.Printf("functionCall: %s %s\n", p.FunctionCall.Name, a)
			}
			if p.Text != "" {
				fmt.Println("text:", p.Text)
			}
		}
	}
	u, _ := json.Marshal(r.Usage)
	fmt.Println("usageMetadata:", string(u))
}

func openhabList(url, token string) (string, int) {
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(url, "/")+"/rest/items?recursive=false&fields=name,label,type,groupNames", nil)
	check(err)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 20 * time.Second}).Do(req)
	check(err)
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		fatal(fmt.Sprintf("openhab: HTTP %d", resp.StatusCode))
	}
	var items []struct {
		Name, Label, Type string
		GroupNames        []string
	}
	check(json.Unmarshal(b, &items))
	var sb strings.Builder
	n := 0
	for _, it := range items {
		if it.Label == "" || it.Type == "Group" {
			continue
		}
		n++
		fmt.Fprintf(&sb, "%s | %s | %s | %s\n", it.Name, it.Label, it.Type, strings.Join(it.GroupNames, ","))
	}
	return sb.String(), n
}

// call performs a request, authenticates via header (the key never appears
// in a URL) and exits with the status and error message on non-200.
func call(key, method, url string, payload any) (time.Duration, []byte, http.Header) {
	var rd io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		check(err)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	check(err)
	req.Header.Set("x-goog-api-key", key)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	t0 := time.Now()
	resp, err := (&http.Client{Timeout: 90 * time.Second}).Do(req)
	if err != nil {
		fatal("request failed: " + strings.ReplaceAll(err.Error(), key, "<key>"))
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	d := time.Since(t0)
	if resp.StatusCode != 200 {
		printLimitHeaders(resp.Header)
		s := string(b)
		if len(s) > 1500 {
			s = s[:1500]
		}
		fatal(fmt.Sprintf("HTTP %d: %s", resp.StatusCode, s))
	}
	return d, b, resp.Header
}

func printLimitHeaders(h http.Header) {
	for k, v := range h {
		lk := strings.ToLower(k)
		if strings.Contains(lk, "ratelimit") || strings.Contains(lk, "retry") || strings.Contains(lk, "quota") {
			fmt.Println("header", k+":", strings.Join(v, ","))
		}
	}
}

// resample converts s16le mono PCM between rates by linear interpolation.
func resample(pcm []byte, from, to int) []byte {
	n := len(pcm) / 2
	in := make([]int16, n)
	for i := range in {
		in[i] = int16(binary.LittleEndian.Uint16(pcm[2*i:]))
	}
	outN := int(int64(n) * int64(to) / int64(from))
	out := make([]byte, 2*outN)
	for i := 0; i < outN; i++ {
		pos := float64(i) * float64(from) / float64(to)
		j := int(pos)
		f := pos - float64(j)
		a := float64(in[j])
		bv := a
		if j+1 < n {
			bv = float64(in[j+1])
		}
		binary.LittleEndian.PutUint16(out[2*i:], uint16(int16(a+(bv-a)*f)))
	}
	return out
}

func wavBytes(pcm []byte, rate int) []byte {
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+len(pcm)))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, uint32(16))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint16(1))
	binary.Write(&b, binary.LittleEndian, uint32(rate))
	binary.Write(&b, binary.LittleEndian, uint32(rate*2))
	binary.Write(&b, binary.LittleEndian, uint16(2))
	binary.Write(&b, binary.LittleEndian, uint16(16))
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(len(pcm)))
	b.Write(pcm)
	return b.Bytes()
}

func check(err error) {
	if err != nil {
		fatal(err.Error())
	}
}

func fatal(msg string) {
	fmt.Fprintln(os.Stderr, "error:", msg)
	os.Exit(1)
}
