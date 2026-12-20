package mission

import "errors"

type Reader interface {
	Read(handle string) (Record, error)
	List() ([]Record, error)
}

var ErrNoWrite = errors.New("mission: no write")
