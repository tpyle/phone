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

Games are kept in memory. Restarting the server ends them. A room is deleted
after nobody has been connected for two hours.
