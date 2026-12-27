# Phone

A self-hosted drawing telephone game (write, draw, describe, repeat, reveal).
The priority is resilience: a dropped connection must never kick a player.

## Layout

- `internal/game/`: rules engine. Pure state machine, no I/O or clock.
  - `game.go`: config, players, host, starting. `round.go`: turns and reveal.
  - `content.go`: text and drawing validation. `view.go`: per-player snapshots.
  - `snapshot.go`: persistence.
- `internal/web/`: embedded browser client. Third party assets are in
  `static/vendor/`, each with its license.
- `cmd/phone/`: the server binary.
- `examples/`: runnable examples. `wiki/`: documentation.

## Status

Done: rules engine, static home page (its forms are disabled).
Next: rooms, websocket transport and seat tokens, then the TypeScript client,
then SQLite persistence.

## Decisions

- The server owns all game state. Clients render full `View` snapshots, so
  reconnecting needs no special path. A snapshot with an unchanged `TurnID` must
  not touch the canvas or text box the player is using.
- Engine methods take `now`; randomness is injected. Keep it that way.
- Times are sent to clients as milliseconds remaining, never as timestamps.
- The turn kind comes from the last usable entry of a chain, not from the round
  number, so players in one round can have different kinds.
- Player IDs are public. Seat tokens belong to the room layer and must never
  appear in a `View`. So does reclaiming a seat with host approval.
- Planned: `github.com/coder/websocket`, `modernc.org/sqlite` (no CGO), and
  esbuild through its Go API. No runtime JS dependencies except vendored CSS.
- Vendored: Pico CSS 2.1.1 (MIT).

## Working here

- `make test`, `make lint`, `make fmt`, `make bench`, `make run`.
- `make lint` runs staticcheck through `go run`, because a preinstalled binary
  built with an older Go cannot read newer export data.
- Commits are signed with a hardware key. Stage changes and give the human the
  commit command.
