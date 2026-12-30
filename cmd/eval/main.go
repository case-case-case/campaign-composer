// Command eval measures how well the model reads briefs. "make eval" runs it with
// a database of its own.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"campaigncomposer/internal/eval"
	"campaigncomposer/internal/llm"
	"campaigncomposer/internal/logging"
)

func main() {
	// An argument and not a variable, because Compose would also take that from
	// .env, where it would confirm every later run.
	confirm := flag.String("confirm", "", `"yes" to ask a model that costs money`)
	flag.Parse()
	// Failed calls are in the report, so nothing is lost.
	logging.Setup(io.Discard)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	err := eval.Command{
		Client:   llm.FromEnv(),
		Database: os.Getenv("DATABASE_URL"),
		Folder:   "/evals",
		Confirm:  *confirm,
		Out:      os.Stdout,
	}.Run(ctx)
	if err != nil {
		fmt.Fprintln(os.Stderr, "eval:", err)
		os.Exit(1)
	}
}
