package idgen

import (
	"crypto/rand"
	"encoding/hex"
)

type Generator struct {
	Bytes int
}

func (g Generator) NewID(prefix string) string {
	width := g.Bytes
	if width <= 0 {
		width = 12
	}
	buf := make([]byte, width)
	if _, err := rand.Read(buf); err != nil {
		panic("idgen: crypto/rand unavailable: " + err.Error())
	}
	return prefix + "-" + hex.EncodeToString(buf)
}
