package gitevidence

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"quantum"
)

const (
	JSONPointer = "json"
	EventRoute  = "event-route"
)

// ErrUnavailable means the snapshot cannot supply a value. Git I/O failures
// should be handled separately so refresh can abort without advancing.
var ErrUnavailable = errors.New("value unavailable")

var invalidPointerEscape = regexp.MustCompile(`~(?:[^01]|$)`)
var pointerUnescape = strings.NewReplacer("~1", "/", "~0", "~")

func ValidateSelection(selection quantum.GitSelection) error {
	switch selection.Kind {
	case JSONPointer:
		if (selection.Argument != "" && !strings.HasPrefix(selection.Argument, "/")) || invalidPointerEscape.MatchString(selection.Argument) {
			return fmt.Errorf("invalid JSON pointer %q", selection.Argument)
		}
	case EventRoute:
		normalized, err := FilePath(selection.Argument)
		if err != nil || normalized != selection.Argument {
			return fmt.Errorf("invalid event registry path %q", selection.Argument)
		}
	default:
		return fmt.Errorf("unknown selection kind %q", selection.Kind)
	}
	return nil
}

// Select evaluates a validated selection using files from one snapshot.
func Select(file string, selection quantum.GitSelection, read func(string) ([]byte, error)) (string, error) {
	var value any
	var err error
	switch selection.Kind {
	case JSONPointer:
		value, err = selectJSON(file, selection.Argument, read)
	case EventRoute:
		value, err = selectRoute(file, selection.Argument, read)
	default:
		return "", fmt.Errorf("unknown selection kind %q", selection.Kind)
	}
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(value)
	return string(data), err
}

func selectJSON(file, pointer string, read func(string) ([]byte, error)) (any, error) {
	data, err := read(file)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("%w: parse %q: %v", ErrUnavailable, file, err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("%w: trailing data in %q", ErrUnavailable, file)
	}
	if pointer != "" {
		for _, token := range strings.Split(pointer[1:], "/") {
			key := pointerUnescape.Replace(token)
			switch node := value.(type) {
			case map[string]any:
				if child, ok := node[key]; ok {
					value = child
					continue
				}
			case []any:
				index, err := strconv.Atoi(key)
				if err == nil && index >= 0 && index < len(node) && strconv.Itoa(index) == key {
					value = node[index]
					continue
				}
			}
			return nil, fmt.Errorf("%w: pointer %q in %q is missing", ErrUnavailable, pointer, file)
		}
	}
	return normalizeNumbers(value), nil
}

// Normalize numeric spelling without rounding or expanding large exponents.
func normalizeNumbers(value any) any {
	switch node := value.(type) {
	case map[string]any:
		for key, child := range node {
			node[key] = normalizeNumbers(child)
		}
	case []any:
		for i, child := range node {
			node[i] = normalizeNumbers(child)
		}
	case json.Number:
		mantissa, exponent := node.String(), new(big.Int)
		if i := strings.IndexAny(mantissa, "eE"); i >= 0 {
			exponent.SetString(mantissa[i+1:], 10)
			mantissa = mantissa[:i]
		}
		digits, negative := strings.CutPrefix(mantissa, "-")
		whole, fraction, _ := strings.Cut(digits, ".")
		digits = strings.TrimLeft(whole+fraction, "0")
		if digits == "" {
			return json.Number("0")
		}
		significant := strings.TrimRight(digits, "0")
		exponent.Add(exponent, big.NewInt(int64(len(digits)-len(significant)-len(fraction))))
		if negative {
			significant = "-" + significant
		}
		if exponent.Sign() != 0 {
			significant += "e" + exponent.String()
		}
		return json.Number(significant)
	}
	return value
}

type Contract struct {
	Version int    `json:"version"`
	Topic   string `json:"topic"`
	Key     string `json:"key"`
}

func selectRoute(consumerPath, registryPath string, read func(string) ([]byte, error)) (Contract, error) {
	var consumer struct{ Supports []int }
	if err := readJSON(consumerPath, read, &consumer); err != nil {
		return Contract{}, err
	}
	contracts, err := PublishedContracts(registryPath, read)
	if err != nil {
		return Contract{}, err
	}
	return HighestCompatible(contracts, consumer.Supports)
}

func PublishedContracts(registryPath string, read func(string) ([]byte, error)) ([]Contract, error) {
	var registry struct{ Published []string }
	if err := readJSON(registryPath, read, &registry); err != nil {
		return nil, err
	}
	contracts := make([]Contract, 0, len(registry.Published))
	seen := make(map[int]bool, len(registry.Published))
	for _, file := range registry.Published {
		if normalized, err := FilePath(file); err != nil || normalized != file {
			return nil, fmt.Errorf("%w: invalid published path %q", ErrUnavailable, file)
		}
		schemaPath := path.Join(path.Dir(registryPath), file)
		var contract Contract
		if err := readJSON(schemaPath, read, &contract); err != nil {
			return nil, err
		}
		if contract.Version <= 0 || contract.Topic == "" || contract.Key == "" || seen[contract.Version] {
			return nil, fmt.Errorf("%w: invalid or duplicate contract in %q", ErrUnavailable, schemaPath)
		}
		seen[contract.Version] = true
		contracts = append(contracts, contract)
	}
	return contracts, nil
}

func HighestCompatible(contracts []Contract, supported []int) (Contract, error) {
	var route Contract
	for _, contract := range contracts {
		if contract.Version > route.Version && slices.Contains(supported, contract.Version) {
			route = contract
		}
	}
	if route.Version == 0 {
		return Contract{}, fmt.Errorf("%w: no compatible published event contract", ErrUnavailable)
	}
	return route, nil
}

func readJSON(file string, read func(string) ([]byte, error), dest any) error {
	data, err := read(file)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return fmt.Errorf("%w: parse %q: %v", ErrUnavailable, file, err)
	}
	return nil
}
