package doguv3

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Parse parses a dogu descriptor serialized as JSON.
func Parse(s string) (*Descriptor, error) {
	if strings.TrimSpace(s) == "" {
		return nil, errors.New("dogu descriptor is empty")
	}

	dogu := &Descriptor{}
	if err := json.Unmarshal([]byte(s), dogu); err != nil {
		return nil, fmt.Errorf("failed to parse dogu descriptor: %w", err)
	}

	return dogu, nil
}
