package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, os.Getenv("DSN"))
	if err != nil {
		panic(err)
	}
	defer pool.Close()
	if _, err := pool.Exec(ctx, `TRUNCATE platform.users, platform.audit_logs RESTART IDENTITY CASCADE`); err != nil {
		panic(err)
	}
	if _, err := pool.Exec(ctx, `TRUNCATE platform.upload_sessions`); err != nil {
		panic(err)
	}
	rows, err := pool.Query(ctx, `SELECT nspname FROM pg_namespace WHERE nspname LIKE 'app\_%' AND nspname <> 'app_template'`)
	if err != nil {
		panic(err)
	}
	var ns []string
	for rows.Next() {
		var n string
		_ = rows.Scan(&n)
		ns = append(ns, n)
	}
	rows.Close()
	for _, n := range ns {
		if _, err := pool.Exec(ctx, fmt.Sprintf(`DROP SCHEMA "%s" CASCADE`, n)); err != nil {
			fmt.Println("DROP SCHEMA", n, "ERR:", err)
		}
		if _, err := pool.Exec(ctx, fmt.Sprintf(`DROP ROLE IF EXISTS "%s"`, n)); err != nil {
			fmt.Println("DROP ROLE", n, "ERR:", err)
		}
	}
	fmt.Println("TRUNCATED")
}
