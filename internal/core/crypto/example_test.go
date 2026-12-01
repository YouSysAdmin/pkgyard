package crypto_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/crypto"
)

// A value is encrypted with a key derived from the operator's secret and read back with the same one.
func ExampleService() {
	svc := crypto.New("an operator secret of enough length")

	stored, err := svc.Encrypt("db-password")
	if err != nil {
		panic(err)
	}

	plain, err := svc.Decrypt(stored)
	if err != nil {
		panic(err)
	}

	fmt.Println(stored != "db-password", plain)
	// Output: true db-password
}

// Each purpose gets its own subkey, so a key for one never opens what another sealed.
func ExampleDeriveKey() {
	a := crypto.DeriveKey("secret", crypto.KeyAtRest)
	b := crypto.DeriveKey("secret", crypto.KeySession)

	fmt.Println(a == b, a == crypto.DeriveKey("secret", crypto.KeyAtRest))
	// Output: false true
}
