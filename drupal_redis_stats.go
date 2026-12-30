/*
This simple CLI application scans a Redis database for Drupal cache content.

It then return statistics about that instance, in plain text or JSON.
*/
package main

import (
	"flag"
	"io"
	"log"
	"os"
	"strings"

	"github.com/gomodule/redigo/redis"

	"github.com/fgm/drupal_redis_stats/output"
	"github.com/fgm/drupal_redis_stats/stats"
)

func getVerboseWriter(quiet bool) io.Writer {
	if quiet {
		return io.Discard
	}
	return os.Stderr
}

func isFlagPassed(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// warn reports the keys the scan could not account for.
func warn(l *log.Logger, cs *stats.CacheStats) {
	switch n := cs.Unrecognized; {
	case n == 1:
		l.Print("skipped 1 key matching no known Drupal format")
	case n > 1:
		l.Printf("skipped %d keys matching no known Drupal format", n)
	}
	switch n := cs.Vanished; {
	case n == 1:
		l.Print("skipped 1 key deleted or expired during the scan")
	case n > 1:
		l.Printf("skipped %d keys deleted or expired during the scan", n)
	}
	if cs.MatchedKeys()+cs.Unrecognized+cs.Vanished > 0 {
		return
	}
	switch n := cs.TotalKeys; n {
	case 0:
		l.Print("the database is empty")
	case 1:
		l.Printf(`the only key in the database does not match "%s"`, cs.MatchPattern())
	default:
		l.Printf(`none of the %d keys in the database match "%s"`, n, cs.MatchPattern())
	}
}

// warnCluster describes the scope of a successful scan. SCAN and DBSIZE
// only describe the connected node when Redis is in cluster mode.
func warnCluster(l *log.Logger, c redis.Conn) {
	info, err := redis.String(c.Do("INFO", "cluster"))
	if err == nil {
		for line := range strings.Lines(info) {
			if value, ok := strings.CutPrefix(line, "cluster_enabled:"); ok {
				switch strings.TrimSpace(value) {
				case "0":
					return
				case "1":
					l.Print("Redis Cluster detected: this report covers only the connected node, not the whole cluster")
					return
				}
			}
		}
	}
	// INFO may be unavailable (e.g. an ACL allowing only scan commands).
	// Preserve the report, but don't imply we've verified it is complete.
	l.Print("could not determine Redis Cluster mode: this report covers only the connected node and may be incomplete")
}

func main() {
	var user, pass string
	var err error
	var quiet bool

	fs := flag.NewFlagSet("cli", flag.ContinueOnError)
	flagUser := fs.String("user", "", "user name if Redis is configured with ACL. Overrides the DSN user.")
	flagPass := fs.String("pass", "", "Password. If it is empty it's asked from the tty. Overrides the DSN password.")
	dsn := fs.String("dsn", "redis://localhost:6379/0", "Can include user and password, per https://www.iana.org/assignments/uri-schemes/prov/redis")
	jsonOutput := fs.Bool("json", false, "Use JSON output.")
	prefix := fs.String("prefix", "", "Drupal cache_prefix setting: its string form, or its 'default' entry. Empty for the redis module default.")
	fs.BoolVar(&quiet, "q", false, "Do not display scan progress")
	if err := fs.Parse(os.Args[1:]); err != nil {
		log.Fatalf("failed parsing flags: %v", err)
	}

	verboseWriter := getVerboseWriter(quiet)

	if user, pass, err = getCredentials(fs, os.Stderr, *dsn, *flagUser, *flagPass); err != nil {
		log.Fatalf("failed obtaining user/pass: %v", err)
	}

	c, err := open(*dsn, user, pass)
	if err != nil {
		log.Fatal(err)
	}
	defer c.Close()

	cs := stats.CacheStats{Prefix: *prefix}
	if err = cs.Scan(c, stats.ScanCount, 0, verboseWriter); err != nil {
		log.Fatalf("failed scanning the database: %v", err)
	}
	warnCluster(log.Default(), c)
	warn(log.Default(), &cs)

	if *jsonOutput {
		_ = output.JSON(os.Stdout, &cs)
	} else {
		output.Text(os.Stdout, &cs)
	}
}
