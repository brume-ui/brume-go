package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

var metadataIdentifier = regexp.MustCompile("^[A-Za-z_][A-Za-z_0-9]*$")

// PostgreSQL's table_constraints view hides keys from SELECT-only roles.
// Look up real, non-partial indexes instead. A composite key does not imply
// that any one of its columns is unique.
const postgresMetadata = `
SELECT json_agg(meta ORDER BY ordinal_position)
FROM (
 SELECT c.table_name,c.column_name,c.data_type,c.is_nullable,c.column_default,
        c.character_maximum_length,c.is_generated,c.is_identity,c.ordinal_position,
        CASE
        WHEN EXISTS (
          SELECT 1 FROM pg_catalog.pg_index i
          WHERE i.indrelid=a.attrelid AND i.indisprimary
            AND a.attnum=ANY((i.indkey::smallint[])[0:i.indnkeyatts-1])
        ) THEN 'PRI'
        WHEN EXISTS (
          SELECT 1 FROM pg_catalog.pg_index i
          WHERE i.indrelid=a.attrelid AND i.indisunique AND i.indisvalid
            AND i.indpred IS NULL AND i.indnkeyatts=1 AND i.indkey[0]=a.attnum
        ) THEN 'UNI' ELSE '' END AS column_key
 FROM information_schema.columns c
 JOIN pg_catalog.pg_namespace n ON n.nspname=c.table_schema
 JOIN pg_catalog.pg_class t ON t.relnamespace=n.oid AND t.relname=c.table_name
 JOIN pg_catalog.pg_attribute a ON a.attrelid=t.oid AND a.attname=c.column_name
 WHERE c.table_schema='%s' AND c.table_name='%s'
) meta`

const mysqlMetadata = `
SELECT JSON_OBJECT(
 'table_name',c.table_name,'column_name',c.column_name,'data_type',c.data_type,
 'column_type',c.column_type,'is_nullable',c.is_nullable,'column_default',c.column_default,
 'character_maximum_length',c.character_maximum_length,'extra',c.extra,
 'column_key',CASE WHEN c.column_key='PRI' THEN 'PRI' WHEN EXISTS (
    SELECT 1 FROM information_schema.statistics s
    WHERE s.table_schema=c.table_schema AND s.table_name=c.table_name AND s.non_unique=0
    GROUP BY s.index_name
    HAVING COUNT(*)=1 AND MAX(s.column_name)=c.column_name AND MAX(s.sub_part) IS NULL
 ) THEN 'UNI' ELSE '' END)
FROM information_schema.columns c
WHERE c.table_schema='%s' AND c.table_name='%s'
ORDER BY c.ordinal_position`

// liveColumns executes a fixed metadata query in a read-only transaction.
// Native client files or environment variables supply all credentials.
func liveColumns(mode, schema, table string) ([]byte, error) {
	if !metadataIdentifier.MatchString(schema) || !metadataIdentifier.MatchString(table) {
		return nil, fmt.Errorf("invalid metadata identifier")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	switch mode {
	case "-live-postgres":
		q := "BEGIN READ ONLY;" + fmt.Sprintf(postgresMetadata, schema, table) + ";ROLLBACK;"
		cmd = exec.CommandContext(ctx, "psql", "-X", "-w", "-qAt", "-v", "ON_ERROR_STOP=1", "-c", q)
	case "-live-mysql":
		q := "START TRANSACTION READ ONLY;" + fmt.Sprintf(mysqlMetadata, schema, table) + ";ROLLBACK;"
		var args []string
		if file := os.Getenv("BRUME_MYSQL_DEFAULTS_FILE"); file != "" {
			args = append(args, "--defaults-file="+file, "--no-login-paths")
		}
		cmd = exec.CommandContext(ctx, "mysql", append(args, "--batch", "--skip-column-names", "--raw", "-e", q)...)
	default:
		return nil, fmt.Errorf("unknown metadata client")
	}
	data, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%s metadata query timed out", mode)
		}
		return nil, fmt.Errorf("%s metadata query failed: %w", mode, err)
	}
	if mode == "-live-mysql" {
		return []byte("[" + strings.ReplaceAll(strings.TrimSpace(string(data)), "\n", ",") + "]"), nil
	}
	return data, nil
}
