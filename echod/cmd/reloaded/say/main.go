// Command say writes German test speech as a WAV (PCM, 16 kHz, mono,
// 16 bit) using Gemini text-to-speech, for the device's dev injection path
// (/run/techo-reloaded/inject.wav). The API key is read from the config file
// and never printed.
//
//	go run ./cmd/reloaded/say -config ../local/config.json -out ../local/inject-time.wav "Wie spät ist es?"
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/patrik-dev/techo5-openhab/echod/internal/lib/audio"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/device"
	"github.com/patrik-dev/techo5-openhab/echod/reloaded/gemini"
)

const rate = 16000

func main() {
	cfgPath := flag.String("config", "../local/config.json", "config file with the Gemini key")
	out := flag.String("out", "", "WAV file to write")
	lead := flag.Duration("lead", 300*time.Millisecond, "silence before the speech")
	tail := flag.Duration("tail", 1200*time.Millisecond, "silence after the speech (lets the end detector fire)")
	flag.Parse()
	text := strings.Join(flag.Args(), " ")
	if *out == "" || text == "" {
		fmt.Fprintln(os.Stderr, "usage: say -out FILE.wav TEXT")
		os.Exit(2)
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fail(err)
	}
	c := gemini.New(cfg.Gemini.APIKey, cfg.Gemini.Model, cfg.Gemini.TTSModel, cfg.Gemini.TTSVoice)
	c.SetTTSFallback(cfg.Gemini.TTSFallback)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pcm, from, err := c.Speak(ctx, text)
	if err != nil {
		fail(err)
	}
	if from != rate {
		conv := audio.NewConverter(from, rate, 1)
		if conv == nil {
			fail(fmt.Errorf("cannot convert %d Hz", from))
		}
		pcm = conv.Run(pcm, make([]int16, 0, len(pcm)*rate/from+1))
	}
	pcm = append(make([]int16, int(lead.Seconds()*rate)), pcm...)
	pcm = append(pcm, make([]int16, int(tail.Seconds()*rate))...)
	if err := os.WriteFile(*out, device.EncodeWAV(pcm), 0o600); err != nil {
		fail(err)
	}
	fmt.Printf("wrote %s: %.2f s at %d Hz (speech from %d Hz)\n", *out, float64(len(pcm))/rate, rate, from)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "say:", err)
	os.Exit(1)
}
