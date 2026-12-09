package mission

import "errors"

type Repository interface {
	Read(handle string) (Record, error)
	Update(handle, writer string, fn func(*Record) error) (Record, error)
	List() ([]Record, error)
	Dir(handle string) (string, error)
	Artifacts(claim Claim) string
	Repos() ([]Repo, error)
	VaultPath() string
}

var ErrNoWrite = errors.New("mission: no write")
