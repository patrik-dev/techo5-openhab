// Command maimport copies the Music Assistant address and token from key/.env (lines "name=value";
// names musicassistant-ip and musicassistant-secret) into the local configuration
// (music_assistant.url and .token) through the config package, keeping a .bak beside it. It prints
// only "ok" or what is missing; never an address or a token (plan 6, task 6).
package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/patrik-dev/techo5-openhab/echod/reloaded/config"
)

const (
	keyHost  = "musicassistant-ip"
	keyToken = "musicassistant-secret"
)

// readEnv returns the value of every "name=value" line of the file (name trimmed, value trimmed of
// space and one pair of quotes); comment and blank lines are skipped.
func readEnv(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(strings.TrimPrefix(sc.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			v = v[1 : len(v)-1]
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, sc.Err()
}

// serverURL turns the owner's host entry (host, host:port or a full http(s) URL) into
// http://host:port, port 8095 when none is given.
func serverURL(h string) string {
	h = strings.TrimSpace(h)
	h = strings.TrimRight(h, "/")
	if !strings.Contains(h, "://") {
		h = "http://" + h
	}
	rest := h[strings.Index(h, "://")+3:]
	if !strings.Contains(rest, ":") || strings.HasSuffix(rest, "]") {
		h += ":8095"
	}
	return h
}

func run(envPath, cfgPath string) (string, int) {
	env, err := readEnv(envPath)
	if err != nil {
		return "key/.env not readable", 1
	}
	var missing []string
	if env[keyHost] == "" {
		missing = append(missing, keyHost)
	}
	if env[keyToken] == "" {
		missing = append(missing, keyToken)
	}
	if len(missing) > 0 {
		return "FUND fehlt: " + strings.Join(missing, "|"), 1
	}
	u := serverURL(env[keyHost])
	if err := config.ValidMAURL(u); err != nil {
		return "the address is not a valid local Music Assistant address: " + err.Error(), 1
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return "the configuration did not load", 1
	}
	if old, err := os.ReadFile(cfgPath); err == nil {
		if err := os.WriteFile(cfgPath+".bak", old, 0o600); err != nil {
			return "backup failed", 1
		}
	}
	cfg.MusicAssistant.URL = u
	cfg.MusicAssistant.Token = env[keyToken]
	if err := cfg.Validate(); err != nil {
		return "the configuration would not be valid", 1
	}
	if err := config.Save(cfgPath, cfg); err != nil {
		return "saving failed", 1
	}
	return "ok", 0
}

func main() {
	envPath := flag.String("env", "key/.env", "env file")
	cfgPath := flag.String("config", "local/config.json", "configuration file")
	flag.Parse()
	msg, code := run(*envPath, *cfgPath)
	fmt.Println(msg)
	os.Exit(code)
}
