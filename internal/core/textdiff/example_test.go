package textdiff_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/core/textdiff"
)

func ExampleUnified() {
	from := []byte("user www-data\nworker_processes 2\n")
	to := []byte("user www-data\nworker_processes auto\n")

	fmt.Print(textdiff.Unified("/etc/nginx/nginx.conf", from, to))
	// Output:
	// --- /etc/nginx/nginx.conf
	// +++ /etc/nginx/nginx.conf
	// @@ -1,2 +1,2 @@
	//  user www-data
	// -worker_processes 2
	// +worker_processes auto
}

func ExampleIsText() {
	fmt.Println(textdiff.IsText([]byte("hello\n")), textdiff.IsText([]byte{0x7f, 'E', 'L', 'F', 0}))
	// Output: true false
}
