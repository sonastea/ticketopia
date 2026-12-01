//go:build !darwin

package persistence

import "github.com/go-sql-driver/mysql"

func configureMigrationDial(*mysql.Config) {}
