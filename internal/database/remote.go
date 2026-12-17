package database

import (
	"database/sql/driver"

	"github.com/tursodatabase/libsql-client-go/libsql"
)

func newRemoteConnector(dsn, authToken string) (driver.Connector, error) {
	opts := []libsql.Option{}
	if authToken != "" {
		opts = append(opts, libsql.WithAuthToken(authToken))
	}
	return libsql.NewConnector(dsn, opts...)
}
