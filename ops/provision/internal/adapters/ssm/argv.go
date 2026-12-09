package ssm

import (
	"errors"
	"fmt"
	"strings"
)

type command []string

const safeArgBytes = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789./_-:@+=,%#?"

const remotePath = "/nix/var/nix/profiles/default/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin"

const scriptPrelude = "set -eu\nset +x\nPATH='" + remotePath + "'\nexport PATH\n"

func (c command) render() (string, error) {
	if len(c) == 0 {
		return "", errors.New("ssm: refusing an empty command")
	}
	var b strings.Builder
	b.WriteString(scriptPrelude)
	b.WriteString("exec")
	for _, arg := range c {
		if err := validateArg(arg); err != nil {
			return "", err
		}
		if arg == "" {
			return "", errors.New("ssm: refusing an empty argument: an empty word cannot be quoted into one")
		}
		b.WriteString(" '")
		b.WriteString(arg)
		b.WriteString("'")
	}
	b.WriteString("\n")
	return b.String(), nil
}

func validateArg(arg string) error {
	for _, r := range arg {
		if !strings.ContainsRune(safeArgBytes, r) {
			return fmt.Errorf("ssm: refusing argument %q: %q is not a bare word a shell cannot re-read", arg, r)
		}
	}
	return nil
}
