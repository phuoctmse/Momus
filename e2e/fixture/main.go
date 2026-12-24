// Command fixture is a tiny data service. The end-to-end tests put it in
// images built FROM scratch, each broken in one way.
package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
)

func main() {
	dir := os.Getenv("DATA")
	file := filepath.Join(dir, "value")
	if filepath.Base(os.Args[0]) == "sh" { // stands in for a shell: sh -c "cmd args"
		f := strings.Fields(os.Args[2])
		c := exec.Command(f[0], f[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		check(c.Run())
		return
	}
	switch os.Args[1] {
	case "put":
		check(os.WriteFile(file, []byte(os.Args[2]), 0o600))
	case "get":
		b, err := os.ReadFile(file)
		check(err)
		fmt.Println(string(b))
	case "ok":
	case "offline":
		ifs, err := net.Interfaces()
		check(err)
		for _, i := range ifs {
			if i.Flags&net.FlagLoopback == 0 && i.Flags&net.FlagUp != 0 {
				check(fmt.Errorf("network interface %s is up", i.Name))
			}
		}
	case "serve":
		if os.Getenv("CRASH") != "" {
			check(fmt.Errorf("cannot log in with %s", os.Getenv("DB_PASSWORD")))
		}
		check(os.WriteFile(filepath.Join(dir, "started"), nil, 0o600))
		_, err := net.Listen("tcp", os.Getenv("LISTEN"))
		check(err)
		ch := make(chan os.Signal, 1)
		signal.Notify(ch, syscall.SIGTERM)
		for range ch {
			if os.Getenv("STUBBORN") == "" {
				return
			}
		}
	}
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
