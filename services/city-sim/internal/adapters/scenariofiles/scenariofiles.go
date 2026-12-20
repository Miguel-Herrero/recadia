// Package scenariofiles reads scenarios from JSON files.
package scenariofiles

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/domain"
	"github.com/Miguel-Herrero/recadia/services/city-sim/internal/ports"
)

// Dir is a directory of scenarios, <name>.json each. It implements ports.Scenarios.
type Dir string

// Load reads <dir>/<name>.json and applies the overrides. A name is never a path.
func (d Dir) Load(name string, seed int64, speed float64) (domain.Scenario, error) {
	if strings.ContainsAny(name, `/\.`) {
		return domain.Scenario{}, ports.ErrUnknownScenario
	}
	s, err := Read(filepath.Join(string(d), name+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return domain.Scenario{}, ports.ErrUnknownScenario
	}
	if err != nil {
		return domain.Scenario{}, err
	}
	return Override(s, seed, speed)
}

// Read parses and validates a scenario file, without overrides.
func Read(path string) (domain.Scenario, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the operator names the scenario file
	if err != nil {
		return domain.Scenario{}, err
	}
	s, err := domain.ParseScenario(data)
	if err != nil {
		return domain.Scenario{}, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

// Override replaces the seed or the speed, when they are not zero, and validates the result.
func Override(s domain.Scenario, seed int64, speed float64) (domain.Scenario, error) {
	if seed != 0 {
		s.Seed = seed
	}
	if speed != 0 {
		s.Speed = speed
	}
	if err := s.Validate(); err != nil {
		return domain.Scenario{}, fmt.Errorf("%s: %w", s.Name, err)
	}
	return s, nil
}
