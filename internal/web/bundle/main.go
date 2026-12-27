// Command bundle compiles the browser client into static/app.js. It runs in the
// directory of package web, through go generate.
package main

import (
	"log"
	"os"

	"github.com/tpyle/phone/internal/web/bundle/client"
)

func main() {
	js, err := client.Build("client/main.ts")
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("static/app.js", js, 0o644); err != nil {
		log.Fatal(err)
	}
}
