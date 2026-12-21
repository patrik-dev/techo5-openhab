"""First setup questions for a Show without configuration.

The defaults come from the new reloaded itself (reloaded -default-config, the same file a Show
without configuration writes for itself); only the answered keys are set. Every answer may be
skipped with Enter: the Show then starts not set up and its page asks for the rest. Secrets are read
with getpass and leave this module only inside the returned file content (sent over ssh stdin).
"""
import json
from urllib.parse import urlsplit

# JSON paths of the answered keys (echod/reloaded/config/config.go).
OPENHAB_URL = ("openhab", "url")
OPENHAB_TOKEN = ("openhab", "token")
GEMINI_KEY = ("gemini", "api_key")


def valid_openhab_url(u):
    """As config.Validate (Go's url.Parse): http or https with a host, no user name or password, no
    blank or control character, a port of digits only. Stricter than Go where Go is loose: the port
    must be 1-65535 (Go takes 99999, which can never connect)."""
    if any(c.isspace() or ord(c) < 0x20 or ord(c) == 0x7f for c in u):
        return False
    try:
        p = urlsplit(u)
        host = p.hostname
        netloc_host = p.netloc.rsplit("@", 1)[-1]
        port_text = netloc_host.rsplit("]", 1)[-1].partition(":")[2] if netloc_host.startswith("[") \
            else netloc_host.partition(":")[2]
        if port_text and not all(c in "0123456789" for c in port_text):
            return False
        port = p.port  # ValueError outside 0-65535
        if port_text and not 1 <= port <= 65535:
            return False
    except ValueError:
        return False
    return p.scheme in ("http", "https") and bool(host) and p.username is None and p.password is None


def _set(cfg, path, value):
    node = cfg
    for k in path[:-1]:
        if not isinstance(node.get(k), dict):
            node[k] = {}
        node = node[k]
    node[path[-1]] = value


def ask(default_json, ask_line, ask_secret, say):
    """Asks the questions; returns the configuration file (UTF-8, no BOM, LF) as bytes."""
    cfg = json.loads(default_json)
    say("")
    say("This Show has no configuration yet. A few questions; Enter skips one, the Show's page asks later.")
    say("Dieser Show hat noch keine Konfiguration. Ein paar Fragen; Enter überspringt eine, die Seite des Show fragt später.")
    url = ""
    while True:
        url = ask_line("openHAB address, e.g. http://openhab.local:8080 (openHAB-Adresse): ").strip()
        if not url or valid_openhab_url(url):
            break
        say("  Please enter an http or https address with a host name, without user name or password.")
        say("  Bitte eine http- oder https-Adresse mit Rechnernamen eingeben, ohne Benutzername und Passwort.")
    if url:
        token = ask_secret("openHAB API token, input hidden (openHAB-Token, Eingabe verborgen): ").strip()
        if token:
            _set(cfg, OPENHAB_URL, url)
            _set(cfg, OPENHAB_TOKEN, token)
        else:
            # An address without a token is a configuration reloaded refuses to start with.
            say("  Without a token the address is not saved either; enter both on the Show's page.")
            say("  Ohne Token wird auch die Adresse nicht gespeichert; beides auf der Seite des Show eintragen.")
    key = ask_secret("Gemini API key, input hidden (Gemini-Schlüssel, Eingabe verborgen): ").strip()
    if key:
        _set(cfg, GEMINI_KEY, key)
    return (json.dumps(cfg, indent=2, ensure_ascii=False) + "\n").encode("utf-8")
