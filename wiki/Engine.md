# Using the engine

`internal/game` does no I/O and never reads the clock. The caller, which is
`internal/room` in this project:

1. serializes access to each `Game`;
2. passes the current time to methods that need it;
3. calls `Tick` at the time given by `NextDeadline`, which must be asked for
   again after every change;
4. sends each player their own `View` after every change;
5. stores `Snapshot` and brings games back with `Restore`.

`Restore` marks everyone as disconnected with paused clocks, so downtime costs
nobody any time.

Submissions carry the `TurnID` from the player's `View`. An answer to an earlier
turn fails with `ErrStaleTurn`, so clients can resend after reconnecting.

Drawings are strokes on a 1600 x 1200 canvas. Clients scale them to the screen.

See `examples/playthrough` for a complete game, and `go doc ./internal/game` for
the API.
