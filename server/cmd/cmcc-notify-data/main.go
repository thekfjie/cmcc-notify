// cmcc-notify-data makes recovery operations available alongside older gateway binaries.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/thekfjie/cmcc-notify/server/internal/recovery"
)

func main() {
	if err := recovery.Run(os.Args[1:], os.Stdout, os.Stderr); err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
