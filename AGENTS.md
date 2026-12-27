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
- `internal/web/`: serves the browser client and QR codes of join links.
  - `client/`: TypeScript sources. `connection.ts` reconnects, `work.ts` keeps a
    turn's work safe, `board.ts` is the drawing model. These have no DOM code
    and are tested in `client.test.ts`. `main.ts` ties everything together,
    `screens.ts` has the screens, `editor.ts` the drawing editor.
  - `static/`: what is served. `app.js` is generated. Third party assets are in
    `static/vendor/`, each with its license.
  - `bundle/`: compiles `client/` to `static/app.js` with esbuild.
- `e2e/`: plays a game in Chrome, without any npm packages.
- `cmd/phone/`: the server binary.
- `examples/`: runnable examples. `wiki/`: documentation.

## Status

The game is playable. Next: SQLite persistence. Until then, a server restart
loses all games.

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
- Planned: `modernc.org/sqlite` (no CGO).
- No npm packages, and no runtime JS dependencies except vendored CSS.
- A screen stays mounted while its key is unchanged, which is what protects the
  canvas and text box from updates. Never build HTML from strings; use `h`.
- Views hold only the chain being revealed, to save data. Clients fetch earlier
  ones with `get_chain`.
- Vendored: Pico CSS 2.1.1 (MIT).

## Working here

- Run `make generate` after changing the client. A test fails otherwise.
- `client/protocol.ts` mirrors the Go types by hand. Change both.
- Client sources run in Node without compilation, so imports need the `.ts`
  extension, and enums and parameter properties are not allowed.
- `SHOTS=dir make e2e` saves screenshots. Look at them after layout changes.
- `make test`, `make lint`, `make fmt`, `make bench`, `make e2e`,
  `make run`.
- `make lint` runs staticcheck through `go run`, because a preinstalled binary
  built with an older Go cannot read newer export data.
- Tests of timeouts use `testing/synctest`, so they need no injected clock and no
  real time. Tests with real connections cannot use it.
- `go run ./examples/bots` plays a game over websockets. With `-url` and `-code`
  the bots fill up a room on a running server.
- Commits are signed with a hardware key. Stage changes and give the human the
  commit command.
