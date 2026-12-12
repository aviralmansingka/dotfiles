package mission

import "errors"

type Reader interface {
	Read(handle string) (Record, error)
	List() ([]Record, error)
}

type Repository interface {
	Reader
	Update(handle, writer string, fn func(*Record) error) (Record, error)
	Dir(handle string) (string, error)
	Artifacts(claim Claim) string
	Repos() ([]Repo, error)
	VaultPath() string
}

var ErrNoWrite = errors.New("mission: no write")
