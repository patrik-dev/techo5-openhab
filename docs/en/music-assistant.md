**English** · [Deutsch](../de/music-assistant.md)

# Setting up Music Assistant for the Show

Goal: Spotify music runs through Music Assistant (MA) on a small server in your home network and plays on
the Show over AirPlay. The Show itself does not play Spotify directly. Music Assistant is optional: radio
and AirPlay from a phone work without it; only the voice search for songs and artists needs it.

As of December 2026, Music Assistant 2.11.1 (stable). The steps follow the official documentation at
music-assistant.io and docs.docker.com. If you already run a Music Assistant (for example as an add-on or a
container), skip to [section 3](#3-spotify-with-soloist).

Replace placeholders in angle brackets (`<server-IP>`) with your own values.

## 1. Server: create a Debian VM

An example with a VM (for example in Proxmox); any Linux computer with Docker in the same network works as
well.

- Operating system: Debian 12 (Bookworm) or 13 (Trixie), **64-bit**.
- Resources: 2 vCPUs, 2 to 3 GB RAM (MA needs at least 2 GB), about 16 GB disk.
- Network: a bridge straight into your home network, **the same network as the Show**, no VLAN in
  between. MA, the Spotify app and the players must be in the same flat network, otherwise discovery (mDNS)
  does not work.
- Fixed IP: create a DHCP reservation for the VM's MAC address in your router.

Alternative, an LXC container (Proxmox): it works, but Docker needs the options **nesting** and **keyctl**
there (Container > Options > Features). Without them Docker does not start reliably. A VM is less fiddly.

Check: on the VM, `ip a` shows the reserved address; `ping <show-IP>` works.

## 2. Install Docker and start Music Assistant

On the VM (as a user with sudo):

```bash
sudo apt update
sudo apt install ca-certificates curl
sudo install -m 0755 -d /etc/apt/keyrings
sudo curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc
sudo chmod a+r /etc/apt/keyrings/docker.asc

sudo tee /etc/apt/sources.list.d/docker.sources <<EOF
Types: deb
URIs: https://download.docker.com/linux/debian
Suites: $(. /etc/os-release && echo "$VERSION_CODENAME")
Components: stable
Architectures: $(dpkg --print-architecture)
Signed-By: /etc/apt/keyrings/docker.asc
EOF

sudo apt update
sudo apt install docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin
sudo docker run hello-world
```

Check: `hello-world` says "Hello from Docker!".

Create the folder and the compose file:

```bash
mkdir -p ~/music-assistant/data
cd ~/music-assistant
nano docker-compose.yml
```

Contents:

```yaml
services:
  music-assistant-server:
    image: ghcr.io/music-assistant/server:latest
    container_name: music-assistant-server
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./data:/data
    environment:
      - LOG_LEVEL=info
```

`latest` is the stable version. `network_mode: host` is required (otherwise player discovery and AirPlay do
not work). Switching between `latest` and `beta` by tag is not intended; stay with `latest`.

Start:

```bash
sudo docker compose up -d
sudo docker compose logs -f
```

Check: open `http://<server-IP>:8095` in a browser and create the admin user (choose name and password
yourself, share them nowhere).

If a firewall runs on the VM, TCP 8095 (web/API), 8097 (audio stream) and 39831 (AirPlay back channel,
possibly up to 49830) must be open. On a fresh Debian VM that is normally not needed.

## 3. Spotify with Soloist

Requirement: Spotify **Premium** (Duo/Family work, Free does not).

Important: Spotify must be set up in MA as a **music provider**, with the **Soloist** engine. The "Spotify
Connect" plugin alone is not enough: it only makes MA a speaker in the Spotify app, but can neither search
nor play titles, and that is exactly what the Show's voice search needs.

1. In MA: Settings > Music providers > add Spotify (under **music providers**, not under plugins).
2. Choose the **Soloist** engine (official from Spotify, the default) and agree to the download. MA
   downloads Soloist itself and keeps it updated.
3. Create an API key: MA points to the Soloist API key page at developer.spotify.com. Log in there and
   choose "Generate API Key". You never give MA your Spotify password.
4. Optional, recommended for a large library: tick "Use my own Spotify developer key (advanced, optional)"
   and enter the **Client ID** of your own Spotify developer app. In that app in the Spotify dashboard, the
   only important setting is the **Redirect URI**, exactly: `https://music-assistant.io/callback`. (Up to 5
   Spotify accounts can use one app; the app's owner needs Premium.)
5. Pair: in the Spotify app (phone or PC, **same account**, **same network**) play any title, tap the
   speaker symbol and choose **"Music Assistant Pairing"**. The setup then continues by itself.

Check: search for something from Spotify in MA and play it in MA's web player (browser, "this device");
the title plays.

Notes: only one stream per account plays at a time. In the Spotify app, "Music Assistant Playback" shows up
during playback; do not pause or skip there, use MA. The first title of a queue starts a little more
slowly.

## 4. AirPlay player

In MA: Settings > Players > Player support. AirPlay is already active on new installations; otherwise "Add
player support" > AirPlay. AirPlay devices appear automatically, usually within a minute.

**The Show appears there only when reloaded runs on it and AirPlay is on** (settings page, card
**AirPlay**). The name is the Show's AirPlay name.

**Duplicate or stale entry:** if MA found the Show before, a second, outdated player may be listed that no
longer answers. Delete it in MA under Settings > Players (open the player > gear > remove player). The
current one reappears by itself while the Show runs. If the name is not unique, enter the player ID on the
Show's settings page under Music Assistant > Erweitert (advanced).

**Several devices and groups:** every device with reloaded (Show, Dot) appears as its own player; enter address
and token (section 5) on each. Create a group on the configuration page under
**Lautsprecher-Gruppen** (or in MA under Settings > Players with the provider "Sync Group Player"). Its name
is the one you say.

**In the Spotify app:** in the plugin "Spotify Connect", under "Connected players", choose every player and
group that is to appear there. In the app they are called, for example, "Echo Dot | Music Assistant".

## 5. Address and token for the Show

1. In MA: Settings > Profile > Security > create a long-lived access token. The token is shown only once.
2. Open the Show's settings page (gear on the device, enter the code) and enter the address
   (`http://<server-IP>:8095`) and the token under **Music Assistant**. **Speichern** (save).
3. The token is like a password: not in a chat, not by mail, not into a repository. If the address
   changes, you must enter the token again (the Show never sends it to a new address).

Check: on the settings page, card **Music Assistant**, press **Verbindung testen** (test connection). The
answer says in one sentence whether MA can be reached, whether the token is valid and whether MA knows the
Show as a speaker. Afterwards `/api/status` shows `reachable` and `player_found` as `true` under
`music_assistant`.

## 6. Maintenance and troubleshooting

**Update** (on the VM, in the folder `~/music-assistant`):

```bash
sudo docker compose pull
sudo docker compose up -d
```

**Backup:** everything important is in `./data`. Stop the container (`sudo docker compose down`), copy the
`data` folder (or use the VM backup), start it again. Do not copy the database between stable and beta.

**Troubleshooting**

- The Show is not found as a player: same network, no VLAN? Does the container run with
  `network_mode: host`? mDNS not blocked in router/switch? Firewall: TCP 39831 open? Does reloaded run on
  the Show, and is AirPlay on?
- The volume jumps back after a few seconds: the Show cannot reach the AirPlay back channel (TCP 39831).
- "Music Assistant Pairing" does not appear or fails: try another device (e.g. phone instead of PC), make
  sure of the same Spotify account and network. With Docker, MA sometimes announces an address that cannot
  be reached internally; another device usually helps.
- The Spotify account already plays elsewhere: depending on the "Take over playback" setting, Soloist takes
  over or reports where it plays.
- Logs: `sudo docker compose logs --tail 200` (live: `-f`). In MA, Settings > Core > Log level can be set to
  `debug`.
- On discovery in general: the network/discovery checklist at music-assistant.io.

Sources: music-assistant.io/installation, /music-providers/spotify, /player-support/airplay, /api and
docs.docker.com/engine/install/debian.
