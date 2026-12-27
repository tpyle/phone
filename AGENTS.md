# Phone

A self-hosted drawing telephone game (write, draw, describe, repeat, reveal).
The priority is resilience: a dropped connection must never kick a player.

## Layout

- `internal/game/`: rules engine. Pure state machine, no I/O or clock.
  - `game.go`: config, players, host, starting. `round.go`: turns and reveal.
  - `content.go`: text and drawing validation. `view.go`: per-player snapshots.
  - `snapshot.go`: persistence.
- `internal/room/`: rooms, seats and sessions, independent of the transport.
  - `hub.go`: finding rooms, codes, tokens. `room.go`: seats, timers, expiry.
  - `session.go`: what a connected device can do.
- `internal/server/`: websocket transport.
  - `protocol.go`: message types and error codes. `limiter.go`: rate limits.
- `internal/web/`: embedded browser client. Third party assets are in
  `static/vendor/`, each with its license.
- `cmd/phone/`: the server binary.
- `examples/`: runnable examples. `wiki/`: documentation.

## Status

Done: rules engine, rooms, websocket transport, static home page (its forms are
disabled). Next: the TypeScript client, then SQLite persistence. Until then, a
server restart loses all games.

## Decisions

- The server owns all game state. Clients render full `View` snapshots, so
  reconnecting needs no special path. A snapshot with an unchanged `TurnID` must
  not touch the canvas or text box the player is using.
- Engine methods take `now`; randomness is injected. Keep it that way.
- Times are sent to clients as milliseconds remaining, never as timestamps.
- The turn kind comes from the last usable entry of a chain, not from the round
  number, so players in one round can have different kinds.
- Player IDs are public. Seat tokens are secret and only their hashes are kept.
- Devices generate their token and must store it before they join, so that a
  join can be repeated if its reply is lost.
- Views are computed when they are sent, not when something changes, so slow
  devices skip states. Do not add a queue of views.
- Lock order: a room's mutex, then the hub's.
- `resume` answers `no_seat` for unknown rooms too. It is not rate limited, and
  must not reveal whether a room exists.
- Only failed lookups count against the rate limit (claims always do), because
  a whole party may share one address.
- Planned: `modernc.org/sqlite` (no CGO), and
  esbuild through its Go API. No runtime JS dependencies except vendored CSS.
- Vendored: Pico CSS 2.1.1 (MIT).

## Working here

- `make test`, `make lint`, `make fmt`, `make bench`, `make run`.
- `make lint` runs staticcheck through `go run`, because a preinstalled binary
  built with an older Go cannot read newer export data.
- Tests of timeouts use `testing/synctest`, so they need no injected clock and no
  real time. Tests with real connections cannot use it.
- `go run ./examples/bots` plays a game over websockets. With `-url` and `-code`
  the bots fill up a room on a running server.
- Commits are signed with a hardware key. Stage changes and give the human the
  commit command.
