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

The default repository is the current directory. The default commit is HEAD.
Use -absent to track a path with no file at the selected commit.
Use -json-pointer to track a value inside a JSON file.
Use -event-route to track the highest compatible contract for a consumer at PATH.`

func gitCommand(args []string, out io.Writer) error {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help")) {
		_, err := fmt.Fprintln(out, gitUsage)
		return err
	}
	command := args[0]
	if command != "track" && command != "refresh" {
		return errors.New(gitUsage)
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	db := flags.String("db", ".quantum.db", "path to the local database")
	repo := flags.String("repo", ".", "repository directory")
	commit := flags.String("commit", "HEAD", "commit or revision to resolve")
	var absent bool
	var pointer, registry string
	if command == "track" {
		flags.BoolVar(&absent, "absent", false, "track an expected file that is absent at this commit")
		flags.StringVar(&pointer, "json-pointer", "", "JSON pointer to the selected value")
		flags.StringVar(&registry, "event-route", "", "repository-relative event registry for a consumer")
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
	if flags.NArg() != wantArgs || strings.TrimSpace(flags.Arg(0)) == "" || (command == "track" && strings.TrimSpace(flags.Arg(1)) == "") {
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
	scope := flags.Arg(0)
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
