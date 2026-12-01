package accountfile_test

import (
	"fmt"

	"github.com/yousysadmin/pkgyard/internal/accountfile"
)

func ExampleFind() {
	passwd := []byte("root:x:0:0:root:/root:/bin/bash\nwww-data:x:33:33:www-data:/var/www:/usr/sbin/nologin\n")

	e, ok := accountfile.Find(passwd, "www-data", accountfile.PasswdFields)
	fmt.Println(ok, e[2], e[5])
	// Output: true 33 /var/www
}

func ExampleMembers() {
	group := []byte("sudo:x:27:alice,bob\n")

	e, _ := accountfile.Find(group, "sudo", accountfile.GroupFields)
	fmt.Println(accountfile.Members(e))
	// Output: [alice bob]
}
