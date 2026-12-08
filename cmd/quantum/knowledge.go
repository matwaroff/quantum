package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"quantum"
	"quantum/internal/store"
)

func knowledgeCommand(command string, args []string, in io.Reader, out io.Writer) error {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	path := flags.String("db", ".quantum.db", "path to the local database")
	var revision int
	var human bool
	var syntax string
	switch command {
	case "record":
		syntax = "record [-db PATH] < entry.json"
	case "read":
		syntax = "read [-db PATH] [-rev REVISION] ID"
		flags.Func("rev", "one-based revision (default: latest)", func(value string) error {
			number, err := strconv.Atoi(value)
			if err != nil || number < 1 {
				return errors.New("revision must be a positive integer")
			}
			revision = number
			return nil
		})
	case "resolve":
		syntax = "resolve [-db PATH] [-human] SCOPE"
		flags.BoolVar(&human, "human", false, "show the review queue and changed evidence as text")
	}
	usage := "Usage: quantum " + syntax
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, usage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, usage)
	}
	if *path == "" {
		return errors.New("database path cannot be empty")
	}
	encoder := json.NewEncoder(out)
	if command == "record" {
		if flags.NArg() != 0 {
			return errors.New(usage)
		}
		ref, err := recordEntry(*path, in)
		if err != nil {
			return err
		}
		return encoder.Encode(ref)
	}
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		return errors.New(usage)
	}
	name := flags.Arg(0)
	runtime, err := store.Load(*path)
	if err != nil {
		return err
	}
	if command == "read" {
		var item quantum.Knowledge
		if revision == 0 {
			item, err = runtime.Latest(name)
		} else {
			item, err = runtime.Read(quantum.Ref{ID: name, Revision: revision})
		}
		if err != nil {
			return err
		}
		return encoder.Encode(item)
	}
	result := runtime.Resolve(name)
	if human {
		return writeReview(out, runtime, result)
	}
	if result.Current == nil {
		result.Current = []quantum.Knowledge{}
	}
	if result.Review == nil {
		result.Review = []quantum.Review{}
	}
	return encoder.Encode(result)
}

func recordEntry(path string, in io.Reader) (quantum.Ref, error) {
	decoder := json.NewDecoder(in)
	decoder.DisallowUnknownFields()
	var entry *quantum.Entry
	if err := decoder.Decode(&entry); err != nil {
		return quantum.Ref{}, fmt.Errorf("decode entry: %w", err)
	}
	if entry == nil || decoder.Decode(new(json.RawMessage)) != io.EOF {
		return quantum.Ref{}, errors.New("record requires exactly one JSON entry object")
	}
	return store.Record(path, *entry)
}

func writeReview(out io.Writer, runtime *quantum.Runtime, result quantum.Resolution) error {
	var report strings.Builder
	if len(result.Current) == 0 {
		fmt.Fprintln(&report, "No current entries.")
	} else {
		fmt.Fprintln(&report, "Current entries")
		for _, item := range result.Current {
			ref := quantum.Ref{ID: item.ID, Revision: item.Revision}
			fmt.Fprintf(&report, "  %s [%s] %s\n", ref, item.Source, item.Text)
		}
	}
	if len(result.Review) == 0 {
		fmt.Fprintln(&report, "No entries need review.")
	}
	for _, row := range result.Review {
		fmt.Fprintln(&report, reviewLine(row))
		previous, err := runtime.Read(row.Path[len(row.Path)-1])
		if err != nil {
			return err
		}
		replacement, err := runtime.Read(row.Replacement)
		if err != nil {
			return err
		}
		fmt.Fprintf(&report, "  Previous [%s] %s\n", previous.Source, previous.Text)
		fmt.Fprintf(&report, "  Replacement [%s] %s\n", replacement.Source, replacement.Text)
	}
	_, err := io.WriteString(out, report.String())
	return err
}
