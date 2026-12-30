// Command browser-otp exercises the same standard TOTP parameters as the
// disposable browser fixture. It accepts a test seed only over stdin.
package main

import (
	"io"
	"os"
	"time"

	"github.com/pquerna/otp/totp"
)

func main() {
	seed, err := io.ReadAll(io.LimitReader(os.Stdin, 33))
	if err != nil || len(seed) != 32 {
		os.Exit(1)
	}
	code, err := totp.GenerateCode(string(seed), time.Now())
	if err != nil {
		os.Exit(1)
	}
	if _, err = io.WriteString(os.Stdout, code); err != nil {
		os.Exit(1)
	}
}
