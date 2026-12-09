package domain

type Secret struct {
	ref   string
	value []byte
}

func NewSecret(ref string, value []byte) Secret {
	copied := make([]byte, len(value))
	copy(copied, value)
	return Secret{ref: ref, value: copied}
}

func (s Secret) Ref() string { return s.ref }

func (s Secret) Len() int { return len(s.value) }

func (s Secret) Empty() bool { return len(s.value) == 0 }

func (s Secret) Bytes() []byte {
	if len(s.value) == 0 {
		return nil
	}
	out := make([]byte, len(s.value))
	copy(out, s.value)
	return out
}

func (s *Secret) Destroy() {
	for i := range s.value {
		s.value[i] = 0
	}
	s.value = nil
}

func (s Secret) String() string { return "[redacted]" }

func (s Secret) GoString() string { return "[redacted]" }

func (s Secret) MarshalJSON() ([]byte, error) { return []byte(`"[redacted]"`), nil }
