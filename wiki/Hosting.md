# Hosting

Download the archive for your system from the
[releases](https://github.com/tpyle/phone/releases), or run `make build` to
create `bin/phone`. It is a single file that needs nothing else.

    phone -addr :8080

macOS and Windows warn about the downloaded program because it is not signed. On
macOS, `xattr -d com.apple.quarantine phone` allows it to run.

For play over the internet, put a reverse proxy with HTTPS in front of it. The
proxy must

- forward websocket upgrades on `/ws`;
- keep the original `Host` header, or browsers are refused as cross-origin;
- set `X-Forwarded-For`, and the server needs `-trust-proxy`. Without the flag,
  all players share one rate limit. Do not use it without a proxy, because
  clients could then fake their address.

## With containers

`examples/hosting` has a complete setup with HTTPS. Point a domain at your
machine, open ports 80 and 443, and run

    cd examples/hosting
    DOMAIN=phone.example.com docker compose up -d --build

Use the same command to update. Games that are being played continue.

The image can also be used alone. Options go after its name:

    docker build -t phone .
    docker run -d -p 8080:8080 -v phone-games:/data phone

It runs as user 65532. If you mount a directory instead of a volume, that user
must be able to write to it.

## Finding out why someone was disconnected

The server logs when players connect and disconnect. With the example setup, use
`docker compose logs phone`.

    msg="player connected" conn=7 room=BCDFG player=K3J5... via=join user_agent="Mozilla/5.0 (iPhone; ..."
    msg="player disconnected" conn=7 room=BCDFG player=K3J5... reason=no_answer after=3m12s

`conn` links the lines of one connection, and `player` those of one person. `via`
is `create`, `join`, `resume` (came back) or `claim` (took over with the host's
approval). The reasons are:

| Reason            | Meaning                                                      |
| ----------------- | ------------------------------------------------------------ |
| `no_answer`       | The device went silent: asleep, or out of reach              |
| `connection_lost` | The network connection broke                                 |
| `device_closed`   | The page was closed or reloaded, or dropped a dead connection |
| `replaced`        | The same player connected again, or opened a second tab      |
| `removed`         | The player left, or the host removed them                    |
| `shutting_down`   | The server was stopped                                       |
| `message_too_big` | The device sent more than any drawing needs                  |

A `resume` soon after a disconnection means that the player got back by
themselves. `seat refused` lines tell why someone could not get in.

The log has no names, addresses, or anything players wrote or drew. It does have
room codes, which let people join while a room exists.

## Saved games

Running games are saved in `phone.db`, or the file given with `-db`. With
`-db ""` they are only kept in memory. After a restart, players reconnect by
themselves, and the time in between does not count. If the server crashes, up to
about a second of changes may be lost.

Only one server can use a database at a time. A second one waits 15 seconds for
the first to stop, and then gives up.

A room is deleted after nobody has been connected for two hours. There is no
need for backups.
