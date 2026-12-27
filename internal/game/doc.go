// Package game implements the rules of a drawing telephone game as a
// deterministic state machine.
//
// Every player starts a chain by writing a prompt. Chains then rotate between
// players, who alternately draw the text they were handed or describe the
// drawing they were handed, until every player has worked on every chain or the
// round limit is reached. The host then reveals the chains one entry at a time.
//
// The package performs no I/O, starts no goroutines and never reads the system
// clock. Callers pass the current time to each method that needs it, call
// [Game.Tick] at or after the time given by [Game.NextDeadline], and send each
// player the result of [Game.View] after every change.
//
// # Disconnections
//
// Losing a connection never costs a player their seat. A disconnected player's
// clock is paused and the round waits for them. Once they have been away for
// [Config.SkipGrace], the host may skip their turn or keep waiting.
//
// # Concurrency
//
// A [Game] is not safe for concurrent use. Callers must serialize access.
package game
