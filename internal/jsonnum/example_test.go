package jsonnum_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/jsonnum"
)

// An integer literal decodes to int64 and a float to float64, and both encode back as written.
func ExampleUnmarshal() {
	var v map[string]any
	if err := jsonnum.Unmarshal([]byte(`{"port": 8080, "ratio": 20.0}`), &v); err != nil {
		panic(err)
	}

	fmt.Printf("%T %T\n", v["port"], v["ratio"])

	out, _ := jsonnum.Marshal(v)
	fmt.Println(string(out))
	// Output:
	// int64 float64
	// {"port":8080,"ratio":20.0}
}

func ExampleFloat() {
	fmt.Println(jsonnum.Float(20), jsonnum.Float(0.5))
	// Output: 20.0 0.5
}

func ExampleNumber() {
	fmt.Printf("%T %T\n", jsonnum.Number("42"), jsonnum.Number("4.2e1"))
	// Output: int64 float64
}
