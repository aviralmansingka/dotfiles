package pisession

import (
	"bufio"
	"encoding/json"
	"io"
	"os"

	"mission.local/prototype/internal/domain/mission"
)

const HeaderLimit = 65536

type Headers struct{}

func (Headers) SessionHeader(file string) (mission.SessionHeader, error) { return Header(file) }

func Header(file string) (mission.SessionHeader, error) {
	f, e := os.Open(file)
	if e != nil {
		return mission.SessionHeader{}, e
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(make([]byte, 4096), HeaderLimit)
	if !scan.Scan() {
		return mission.SessionHeader{HeaderErr: io.EOF}, nil
	}
	var h mission.SessionHeader
	if e := json.Unmarshal(scan.Bytes(), &h); e != nil {
		return mission.SessionHeader{HeaderErr: e}, nil
	}
	return h, nil
}
