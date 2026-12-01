package netproxy_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/netproxy"
)

// A cloud metadata service is always reached directly, never through the proxy.
func ExampleMetadata() {
	fmt.Println(netproxy.Metadata("169.254.169.254"))
	fmt.Println(netproxy.Metadata("metadata.google.internal"))
	fmt.Println(netproxy.Metadata("example.com"))
	// Output:
	// true
	// true
	// false
}
