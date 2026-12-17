package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"
	"unicode"
)

const resolveTimeout = 5 * time.Second
const defaultResolverAddr = "127.0.0.1:7070"
const maxResolverResponseSize = 4096

func runResolver(ctx context.Context, command string, args []string, logger *slog.Logger, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	addr := flags.String("addr", defaultResolverAddr, "Resolver TCP address")
	flags.Usage = func() {
		usage := "Usage: linkctl " + command + " [-addr HOST:PORT]"
		if command == "resolve" {
			usage += " CODE"
		}
		fmt.Fprintln(stderr, usage)
		flags.PrintDefaults()
	}

	if err := flags.Parse(args); err != nil {
		return 2
	}
	if strings.TrimSpace(*addr) == "" {
		logger.ErrorContext(ctx, "-addr cannot be empty")
		flags.Usage()
		return 2
	}
	request := "PING"
	if command == "resolve" {
		code := flags.Arg(0)
		if flags.NArg() != 1 || code == "" || strings.IndexFunc(code, unicode.IsSpace) >= 0 {
			logger.ErrorContext(ctx, "resolve requires one nonempty code without whitespace")
			flags.Usage()
			return 2
		}
		request = "RESOLVE " + code
	} else if flags.NArg() != 0 {
		logger.ErrorContext(ctx, "ping does not accept positional arguments")
		flags.Usage()
		return 2
	}

	line, err := queryResolver(ctx, *addr, request)
	if err != nil {
		logger.ErrorContext(ctx, "resolver request failed", slog.Any("error", err))
		return 1
	}
	result, ok := line, line == "PONG"
	if command == "resolve" {
		result, ok = strings.CutPrefix(line, "OK ")
	}
	if !ok || result == "" {
		fmt.Fprintf(stderr, "resolver answered: %s\n", line)
		return 1
	}
	if _, err := fmt.Fprintln(stdout, result); err != nil {
		logger.ErrorContext(ctx, "write resolver result failed", slog.Any("error", err))
		return 1
	}
	return 0
}

func queryResolver(ctx context.Context, addr, request string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	dialer := net.Dialer{}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return "", fmt.Errorf("connect to resolver failed: %w", err)
	}
	defer func() {
		_ = conn.Close()
	}()

	stop := context.AfterFunc(ctx, func() {
		_ = conn.SetDeadline(time.Now())
	})
	defer stop()

	if _, err := io.WriteString(conn, request+"\n"); err != nil {
		return "", fmt.Errorf("write resolver request failed: %w", err)
	}

	// One extra byte distinguishes an oversized response from an exact-limit line.
	line, err := bufio.NewReader(io.LimitReader(conn, maxResolverResponseSize+1)).ReadString('\n')
	if len(line) > maxResolverResponseSize {
		return "", fmt.Errorf("resolver response exceeds size limit of %d bytes", maxResolverResponseSize)
	}
	if err != nil {
		return "", fmt.Errorf("read resolver response failed: %w", err)
	}
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"), nil
}
