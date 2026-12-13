// passwordhash reads an initial administrator password from stdin so the
// offline installer can prepare its database seed without logging plaintext.
package main

import (
	"fmt"
	"io"
	"os"

	"golang.org/x/crypto/bcrypt"
)

func main() {
	password, err := io.ReadAll(io.LimitReader(os.Stdin, 73))
	if err != nil || len(password) < 12 || len(password) > 72 {
		fmt.Fprintln(os.Stderr, "initial administrator password must contain 12 to 72 bytes")
		os.Exit(1)
	}
	hash, err := bcrypt.GenerateFromPassword(password, bcrypt.DefaultCost)
	if err != nil {
		fmt.Fprintln(os.Stderr, "could not hash the initial administrator password")
		os.Exit(1)
	}
	fmt.Println(string(hash))
}
