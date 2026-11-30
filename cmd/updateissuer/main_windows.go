package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"time"
	"webdavmount/internal/updateissuer"
)

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("use init, public or prepare")
	}
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	key := fs.String("key", "", "absolute protected key path")
	id := fs.String("key-id", "", "new key identifier")
	config := fs.String("config", "", "absolute release config path")
	output := fs.String("output", "", "new absolute upload directory")
	if e := fs.Parse(args[1:]); e != nil || fs.NArg() != 0 {
		return errors.New("invalid options")
	}
	switch args[0] {
	case "init":
		if _, e := updateissuer.Init(*key, *id); e != nil {
			return e
		}
		p, e := updateissuer.PublicHex(*key)
		if e != nil {
			return e
		}
		return json.NewEncoder(out).Encode(p)
	case "public":
		p, e := updateissuer.PublicHex(*key)
		if e != nil {
			return e
		}
		return json.NewEncoder(out).Encode(p)
	case "prepare":
		c, e := updateissuer.ReadConfig(*config)
		if e != nil {
			return e
		}
		if e = updateissuer.Prepare(c, *output, time.Now()); e != nil {
			return e
		}
		_, e = fmt.Fprintln(out, "Upload directory created; signature and installer hash verified. No files uploaded.")
		return e
	default:
		return errors.New("use init, public or prepare")
	}
}
func main() {
	if e := run(os.Args[1:], os.Stdout); e != nil {
		fmt.Fprintln(os.Stderr, "Update publisher failed:", e)
		os.Exit(1)
	}
}
