package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"text/tabwriter"
)

// DatabasesCommand is a command for listing managed databases.
type DatabasesCommand struct{}

// Run executes the command.
func (c *DatabasesCommand) Run(_ context.Context, args []string) (err error) {
	fs := flag.NewFlagSet("litestream-databases", flag.ContinueOnError)
	configPath, noExpandEnv := registerConfigFlag(fs)
	fs.Usage = c.Usage
	if err := fs.Parse(args); err != nil {
		return err
	} else if fs.NArg() != 0 {
		return fmt.Errorf("too many arguments")
	}

	// Load configuration.
	if *configPath == "" {
		*configPath = DefaultConfigPath()
	}
	config, err := ReadConfigFile(*configPath, !*noExpandEnv)
	if err != nil {
		return err
	}

	// List all databases.
	w := tabwriter.NewWriter(os.Stdout, 0, 8, 2, ' ', 0)
	defer w.Flush()

	fmt.Fprintln(w, "path\treplica\tsource")
	for _, dbConfig := range config.DBs {
		// Handle directory configuration
		if dbConfig.Directory != "" {
			dbs, err := NewDBsFromDirectoryConfig(dbConfig)
			if err != nil {
				return err
			}
			for _, db := range dbs {
				fmt.Fprintf(w, "%s\t%s\t%s\n",
					db.Path(),
					db.Replica.Client.Type(),
					"directory:"+dbConfig.Directory)
			}
		} else {
			// Handle single database configuration
			db, err := NewDBFromConfig(dbConfig)
			if err != nil {
				return err
			}

			fmt.Fprintf(w, "%s\t%s\t%s\n",
				db.Path(),
				db.Replica.Client.Type(),
				"config")
		}
	}

	return nil
}

// Usage prints the help screen to STDOUT.
func (c *DatabasesCommand) Usage() {
	fmt.Printf(`
The databases command lists all databases in the configuration file.

This command supports both single database configurations and directory
watching configurations. For directory watching, all databases found in
the watched directories will be listed.

Usage:

	litestream databases [arguments]

Arguments:

	-config PATH
	    Specifies the configuration file.
	    Defaults to %s

	-no-expand-env
	    Disables environment variable expansion in configuration file.

Output Columns:

	path     - Path to the database file
	replica  - Type of replica (file, s3, gs, abs, sftp, nats)
	source   - Source of database config (config or directory:<path>)

`[1:],
		DefaultConfigPath(),
	)
}
