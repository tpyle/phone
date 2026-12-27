# Hosting

`make build` creates `bin/phone`, a single static binary.

    bin/phone -addr :8080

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

## Saved games

Running games are saved in `phone.db`, or the file given with `-db`. With
`-db ""` they are only kept in memory. After a restart, players reconnect by
themselves, and the time in between does not count. If the server crashes, up to
about a second of changes may be lost.

Only one server can use a database at a time. A second one waits 15 seconds for
the first to stop, and then gives up.

A room is deleted after nobody has been connected for two hours. There is no
need for backups.
