package main

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/goccy/go-yaml"
)

const (
	configName     = "goom.yml"
	maxConfigBytes = 64 << 10
)

type Config struct {
	Exclude           []string `yaml:"exclude"`
	DryRun            bool     `yaml:"dry_run"`
	HeadroomMiB       uint64   `yaml:"headroom_mib"`
	HeadroomPercent   uint64   `yaml:"headroom_percent"`
	MinimumProcessMiB uint64   `yaml:"minimum_process_mib"`
	PressureSamples   int      `yaml:"pressure_samples"`
	RecoverySeconds   int      `yaml:"recovery_seconds"`
	RoguePercent      uint64   `yaml:"rogue_percent"`
	LogSizeMiB        int64    `yaml:"log_size_mib"`
}

type configFile struct {
	config      Config
	data        []byte
	err         error
	initialized bool
	retry       bool
}

//go:embed default.yml
var defaultConfig []byte

var errConfigSize = errors.New("goom.yml must contain 1-65536 bytes of YAML")

func (config *Config) excluded(name string) bool {
	if name == "" {
		return true
	}

	for _, pattern := range config.Exclude {
		if strings.Contains(name, pattern) {
			return true
		}
	}

	return false
}

func (file *configFile) reload(root *os.Root) (bool, error) {
	data, err := readConfig(root, !file.initialized)

	file.initialized = true
	file.retry = err != nil && !errors.Is(err, errConfigSize)

	if err != nil {
		return false, err
	}

	if file.data != nil && bytes.Equal(file.data, data) {
		return false, file.err
	}

	file.data = data
	file.config, file.err = decodeConfig(data)

	return true, file.err
}

func readConfig(root *os.Root, initialize bool) ([]byte, error) {
	file, err := root.Open(configName)
	if initialize && errors.Is(err, os.ErrNotExist) {
		file, err = root.OpenFile(configName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}

		_, err = file.Write(defaultConfig)
		closeErr := file.Close()

		return defaultConfig, errors.Join(err, closeErr)
	}

	if err != nil {
		return nil, err
	}

	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, maxConfigBytes+1))
	if err != nil {
		return nil, err
	}

	if len(data) > maxConfigBytes || len(bytes.TrimSpace(data)) == 0 {
		return nil, errConfigSize
	}

	return data, nil
}

func decodeConfig(data []byte) (Config, error) {
	config := Config{
		HeadroomMiB:       2048,
		HeadroomPercent:   5,
		MinimumProcessMiB: 500,
		PressureSamples:   4,
		RecoverySeconds:   3,
		RoguePercent:      60,
		LogSizeMiB:        5,
	}

	decoder := yaml.NewDecoder(bytes.NewReader(data), yaml.DisallowUnknownField())

	err := decoder.Decode(&config)
	if err != nil {
		return Config{}, err
	}

	err = decoder.Decode(new(Config))
	if !errors.Is(err, io.EOF) {
		return Config{}, errors.New("expected one YAML document")
	}

	if config.HeadroomPercent == 0 || config.HeadroomPercent > 25 || config.HeadroomMiB > 1<<30 {
		return Config{}, errors.New("headroom_percent must be 1-25 and headroom_mib at most 1073741824")
	}

	if config.MinimumProcessMiB == 0 || config.MinimumProcessMiB > 1<<30 || config.RoguePercent > 100 {
		return Config{}, errors.New("minimum_process_mib must be 1-1073741824 and rogue_percent 0-100")
	}

	if config.PressureSamples < 2 || config.PressureSamples > 300 || config.RecoverySeconds < 1 || config.RecoverySeconds > 300 {
		return Config{}, errors.New("pressure_samples must be 2-300 and recovery_seconds 1-300")
	}

	if config.LogSizeMiB < 1 || config.LogSizeMiB > 1024 || len(config.Exclude) > 1024 {
		return Config{}, errors.New("log_size_mib must be 1-1024; at most 1024 exclusions")
	}

	for index, pattern := range config.Exclude {
		pattern = strings.TrimSpace(pattern)
		if pattern == "" {
			return Config{}, fmt.Errorf("empty exclusion at index %d", index)
		}

		config.Exclude[index] = strings.ToLower(pattern)
	}

	return config, nil
}
