package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"quantum"
	"quantum/internal/gitevidence"
	"quantum/internal/store"
)

const gitUsage = `Usage:
  quantum git track [-db PATH] [-repo DIR] [-commit REV] [-absent | -json-pointer POINTER | -event-route REGISTRY] SCOPE ID PATH
  quantum git refresh [-db PATH] [-repo DIR] [-commit REV] SCOPE
  quantum git candidates [-repo DIR] [-commit REV] [PATH]
  quantum git capture [-db PATH] [-repo DIR] [-commit REV] [-batch] SCOPE

The default repository is the current directory. The default commit is HEAD.
Use -absent to track a path with no file at the selected commit.
Use -json-pointer to track a value inside a JSON file.
Use -event-route to track the highest compatible contract for a consumer at PATH.
Use -batch to read an array of items and their citations from stdin.`

func gitCommand(args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help")) {
		_, err := fmt.Fprintln(out, gitUsage)
		return err
	}
	command := args[0]
	if command != "track" && command != "refresh" && command != "candidates" && command != "capture" {
		return errors.New(gitUsage)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	db := flags.String("db", ".quantum.db", "path to the local database")
	repo := flags.String("repo", ".", "repository directory")
	commit := flags.String("commit", "HEAD", "commit or revision to resolve")
	var absent bool
	var batch bool
	var pointer, registry string
	if command == "track" {
		flags.BoolVar(&absent, "absent", false, "track an expected file that is absent at this commit")
		flags.StringVar(&pointer, "json-pointer", "", "JSON pointer to the selected value")
		flags.StringVar(&registry, "event-route", "", "repository-relative event registry for a consumer")
	}
	if command == "capture" {
		flags.BoolVar(&batch, "batch", false, "record items and citations from stdin")
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			_, err := fmt.Fprintln(out, gitUsage)
			return err
		}
		return fmt.Errorf("%w\n%s", err, gitUsage)
	}
	wantArgs := 1
	if command == "track" {
		wantArgs = 3
	}
	if command == "candidates" && flags.NArg() == 0 {
		wantArgs = 0
	}
	if flags.NArg() != wantArgs || (wantArgs > 0 && strings.TrimSpace(flags.Arg(0)) == "") || (command == "track" && strings.TrimSpace(flags.Arg(1)) == "") {
		return errors.New(gitUsage)
	}
	if *db == "" || *repo == "" || *commit == "" {
		return errors.New("database path, repository directory, and revision must be nonempty")
	}
	var selection *quantum.GitSelection
	var selectionCount int
	flags.Visit(func(option *flag.Flag) {
		switch option.Name {
		case "json-pointer":
			selection = &quantum.GitSelection{Kind: gitevidence.JSONPointer, Argument: pointer}
			selectionCount++
		case "event-route":
			selection = &quantum.GitSelection{Kind: gitevidence.EventRoute, Argument: filepath.ToSlash(registry)}
			selectionCount++
		}
	})
	if selectionCount > 1 || selection != nil && absent {
		return errors.New("choose one of -absent, -json-pointer, or -event-route")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	snapshot, err := gitevidence.Open(ctx, *repo, *commit)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	if command == "candidates" {
		path := flags.Arg(0)
		if path != "" {
			path, err = gitevidence.FilePath(path)
			if err != nil {
				return err
			}
		}
		candidates, err := snapshot.Candidates(ctx, path)
		if err != nil {
			return err
		}
		return encoder.Encode(struct {
			Commit     string                  `json:"commit"`
			Candidates []gitevidence.Candidate `json:"candidates"`
		}{snapshot.Commit, candidates})
	}
	scope := flags.Arg(0)
	if command == "capture" {
		var items []store.CaptureItem
		if batch {
			decoder := json.NewDecoder(in)
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(&items); err != nil {
				return fmt.Errorf("decode capture batch: %w", err)
			}
			if len(items) == 0 || decoder.Decode(new(json.RawMessage)) != io.EOF {
				return errors.New("capture -batch requires one nonempty JSON array")
			}
		}
		result, err := store.CaptureGit(ctx, *db, scope, snapshot, items)
		if err != nil {
			return err
		}
		return encoder.Encode(result)
	}
	if command == "track" {
		path, err := gitevidence.FilePath(flags.Arg(2))
		if err != nil {
			return err
		}
		ref, err := store.TrackGit(ctx, *db, scope, flags.Arg(1), path, snapshot, absent, selection)
		if err != nil {
			return err
		}
		return encoder.Encode(ref)
	}
	result, err := store.RefreshGit(ctx, *db, scope, snapshot)
	if err != nil {
		return err
	}
	return encoder.Encode(result)
}
