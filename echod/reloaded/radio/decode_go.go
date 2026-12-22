package radio

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/safego"
)

// goBuffer holds the start of the stream while the decoder looks for its first frame.
const goBuffer = 32 << 10

// goDecoder is a decoder inside the daemon, for an image without ffmpeg. It looks like a process to
// the source: Terminate and Kill cut its input and output, Exited closes once its goroutine is over.
type goDecoder struct {
	in     *io.PipeReader
	out    *io.PipeWriter
	exited chan struct{}

	mu      sync.Mutex
	stopped bool
	why     string
}

// newGoDecoder starts decode on what is written to the decoder's stdin; it gives 48 kHz stereo s16le.
func newGoDecoder(decode func(*bufio.Reader) (io.Reader, error)) *decoder {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	g := &goDecoder{in: inR, out: outW, exited: make(chan struct{})}
	safego.Go("radio decoder", func() {
		defer close(g.exited)
		err := errors.New("decoder panicked")
		safego.Run("radio decoder", func() { err = run(decode, inR, outW) })
		if err != nil {
			g.fail(err)
		}
		_ = inR.Close() // the feeder's next write fails instead of waiting for ever
		_ = outW.Close()
	})
	return &decoder{stdin: inW, stdout: outR, p: g, errs: g.reason}
}

func run(decode func(*bufio.Reader) (io.Reader, error), in io.Reader, out io.Writer) error {
	pcm, err := decode(bufio.NewReaderSize(in, goBuffer))
	if err != nil {
		return err
	}
	_, err = io.CopyBuffer(out, pcm, make([]byte, blockBytes))
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return nil // the stream ended inside a frame
	}
	return err
}

// fail keeps why the decoder ended, unless it was told to.
func (g *goDecoder) fail(err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.stopped {
		return
	}
	g.why = err.Error()
	slog.Warn("radio: decoder ended", "why", redact(g.why))
}

func (g *goDecoder) reason() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.why
}

func (g *goDecoder) Terminate() error {
	g.mu.Lock()
	g.stopped = true
	g.mu.Unlock()
	_ = g.in.Close()
	return g.out.Close()
}

func (g *goDecoder) Kill() error             { return g.Terminate() }
func (g *goDecoder) Exited() <-chan struct{} { return g.exited }
