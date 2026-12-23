# Scorebug server

Follows ESPN's push channel for NFL scores and passes each change to the [scorebug](https://github.com/BrandonKowalski/scorebug) on your network. If push drops, it polls ESPN until push is back.

## Run

```
docker compose up -d --build
```

Open `http://<server>:8787` to see the status and set the TV delay.

## Connect the scorebug

Either enter `<server>:8787` in the WiFi setup page, or send this line over USB serial at 115200 baud:

```
server 192.168.1.10:8787
```

In the Mac app, choose Server from the Scorebug menu. It looks on `localhost:8787` until you change it.

## Settings

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8787` | Port to listen on |
| `LEAGUE` | `football/nfl` | ESPN sport and league. `hockey/nhl` is useful for testing |
| `DATA_DIR` | `/data` in Docker | Where the TV delay is saved |

## Endpoints

| Path | What it does |
|---|---|
| `GET /stream` | One line of JSON per change, blank lines as heartbeats |
| `GET /scoreboard` | The current scores |
| `GET /status` | Source, delay and connected screens |
| `PUT /delay` | `{"delaySeconds": 10}`, 0 to 120 |
| `GET /healthz` | 200 while scores are fresh |

There is no login, so keep it on your home network. ESPN's feeds are undocumented and can change without notice.
