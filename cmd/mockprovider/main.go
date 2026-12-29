// Command mockprovider runs the fake SMS and email service.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"campaigncomposer/internal/logging"
	"campaigncomposer/internal/mockprovider"
)

const (
	address         = ":8081"
	shutdownTimeout = 5 * time.Second
)

func main() {
	logging.Setup(os.Stderr)
	if err := run(); err != nil {
		slog.Error("mock provider stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	config, err := configFromEnv(os.Getenv)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	server := &http.Server{
		Addr:              address,
		Handler:           mockprovider.New(config),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		ErrorLog:          logging.Server(),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- server.ListenAndServe() }()
	slog.Info("mock provider listening", "address", address)

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	// A scripted delay can outlast the timeout; cut those connections.
	if err := server.Shutdown(shutdownCtx); errors.Is(err, context.DeadlineExceeded) {
		_ = server.Close()
	} else if err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}

// configFromEnv overrides the defaults with the MOCK_ variables. Empty means the default.
func configFromEnv(getenv func(string) string) (mockprovider.Config, error) {
	config := mockprovider.DefaultConfig()
	var errs []error
	read := func(name string, parse func(string) error) {
		if value := getenv(name); value != "" {
			if err := parse(value); err != nil {
				errs = append(errs, fmt.Errorf("%s=%q: %w", name, value, err))
			}
		}
	}
	delay := func(to *time.Duration) func(string) error {
		return func(value string) error {
			d, err := time.ParseDuration(value)
			if err != nil || d < 0 {
				return errors.New("want a duration of 0 or more, such as 50ms")
			}
			*to = d
			return nil
		}
	}
	rate := func(to *float64) func(string) error {
		return func(value string) error {
			f, err := strconv.ParseFloat(value, 64)
			// Written this way round so that NaN is refused too.
			if err != nil || !(f >= 0 && f <= 1) {
				return errors.New("want a number from 0 to 1")
			}
			*to = f
			return nil
		}
	}

	read("MOCK_MIN_DELAY", delay(&config.MinDelay))
	read("MOCK_MAX_DELAY", delay(&config.MaxDelay))
	read("MOCK_SLOW_RATE", rate(&config.SlowRate))
	read("MOCK_ERROR_RATE", rate(&config.ErrorRate))
	read("MOCK_THROTTLE_RATE", rate(&config.ThrottleRate))
	read("MOCK_DROP_RATE", rate(&config.DropRate))
	read("MOCK_LIMIT", func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return errors.New("want a whole number of 1 or more")
		}
		config.Limit = n
		return nil
	})

	if config.MaxDelay < config.MinDelay {
		errs = append(errs, fmt.Errorf("MOCK_MAX_DELAY (%v) is below MOCK_MIN_DELAY (%v)", config.MaxDelay, config.MinDelay))
	}
	if sum := config.SlowRate + config.ErrorRate + config.ThrottleRate + config.DropRate; sum > 1+1e-9 { // room for rounding
		errs = append(errs, fmt.Errorf("MOCK_SLOW_RATE, MOCK_ERROR_RATE, MOCK_THROTTLE_RATE and MOCK_DROP_RATE add up to %v, more than 1", sum))
	}
	return config, errors.Join(errs...)
}
