// SPDX-License-Identifier: AGPL-3.0-only

package api

import (
	"context"
	"net/http"

	"github.com/Musiker15/tuplekit/internal/driver"
)

// getPartitions shows how a table is partitioned: its key, the table it is
// a partition of and its partitions. Partitions and parents in schemas the
// user may not see are left out, and so are sums that include them.
func (a *API) getPartitions(w http.ResponseWriter, r *http.Request, rc *Req) error {
	t, err := a.resolveTarget(r, rc, true)
	if err != nil {
		return err
	}
	table := r.URL.Query().Get("table")
	if table == "" || len(table) > 128 {
		return invalid("table", "table is required")
	}
	rc.Target += " table:" + table
	pr, ok := t.drv.(driver.PartitionReader)
	if !ok {
		return errorf(http.StatusUnprocessableEntity, "not_supported", "partitions are shown for PostgreSQL only")
	}
	ctx, cancel := context.WithTimeout(r.Context(), introspectionTimeout)
	defer cancel()
	db, _, err := a.openDB(ctx, rc, t.conn, t.database)
	if err != nil {
		return dbError(rc, err)
	}
	// The driver leaves out partitions in schemas the user may not see and
	// does not sum up rows and sizes that include them.
	p, found, err := pr.Partitioning(ctx, db, t.schema, table, rc.Principal.VisibleSchemas(t.conn.ID, t.database))
	if err != nil {
		return dbError(rc, err)
	}
	if !found {
		return errNotFound
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}
