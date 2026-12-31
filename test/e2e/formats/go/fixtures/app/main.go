package main

import (
	"fmt"

	greeter "git.example.com/e2e/Greeter"
	"github.com/google/uuid"
)

func main() {
	fmt.Println(greeter.Hello(), uuid.NewSHA1(uuid.NameSpaceURL, []byte("packhouse")).String())
}
