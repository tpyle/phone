# Websocket protocol

Connect to `/ws` and exchange JSON text messages. Field details are in
`go doc ./internal/server ClientMessage` and `ServerMessage`.

## Getting a seat

Generate a random token of 32 to 128 characters and store it *before* sending
the first message. Whoever has the token has the seat.

| Message  | Fields                    | Purpose                                 |
| -------- | ------------------------- | --------------------------------------- |
| `create` | `name`, `token`           | Open a room and become its host         |
| `join`   | `code`, `name`, `token`   | Take a seat; safe to repeat             |
| `resume` | `code`, `token`           | Return to a seat                        |
| `look`   | `code`                    | List the players who are away           |
| `claim`  | `code`, `player`, `token` | Ask the host for the seat of one of them |

    -> {"type":"join","id":1,"code":"BCDFG","name":"Ann","token":"..."}
    <- {"type":"ok","id":1}
    <- {"type":"joined","code":"BCDFG","player":"..."}
    <- {"type":"view","view":{...}}

`joined` and the first `view` may arrive before `ok`. After a failure, try again
on the same connection. After `claim`, `joined` follows once the host agrees.

## Playing

| Message          | Fields             | Who     |
| ---------------- | ------------------ | ------- |
| `draft`          | `turn`, `content`  | anyone  |
| `submit`         | `turn`, `content`  | anyone  |
| `leave`          |                    | anyone  |
| `set_max_rounds` | `max_rounds`       | host    |
| `start`          |                    | host    |
| `skip`           | `turn`, `player`   | host    |
| `remove`         | `player`           | host    |
| `reveal_next`    |                    | host    |
| `get_chain`      | `chain`            | anyone  |
| `play_again`     |                    | host    |
| `answer_claim`   | `claim`, `approve` | host    |

Copy `turn` from the task in the current view. Each request gets an `ok` or an
`error` with the same `id`. The reply to `get_chain` is a `chain` instead. It
works for chains that were revealed; views only hold the current one.

A `view` arrives after every change and holds the complete state. States may be
skipped on slow connections. The host's view message also has `claims`.

## Reconnecting

- Close code **4000**: the session ended on purpose. The reason is an error code,
  such as `replaced` (opened in another tab) or `removed`. Do not reconnect.
- To find out if a connection still works, send `ping` and wait for the `ok`.
- Anything else: reconnect and send `resume`. On `no_seat`, the game is over or
  the seat was given to another device.
