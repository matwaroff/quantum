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
	"strings"

	"quantum/internal/gitevidence"
	"quantum/internal/store"
)

const gitUsage = `Usage:
  quantum git track [-db PATH] [-repo DIR] [-commit REV] SCOPE ID PATH
  quantum git refresh [-db PATH] [-repo DIR] [-commit REV] SCOPE

The default repository is the current directory. The default commit is HEAD.`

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
		ref, err := store.TrackGit(ctx, *db, scope, flags.Arg(1), path, snapshot)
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
