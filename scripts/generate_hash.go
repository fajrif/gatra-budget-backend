// Command generate_hash generates a bcrypt password hash.
package main

import (
	"fmt"
	"golang.org/x/crypto/bcrypt"
)

func main() {
	password := "Password123!"
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		panic(err)
	}
	fmt.Println("Password:", password)
	fmt.Println("Bcrypt hash:", string(hash))
}
