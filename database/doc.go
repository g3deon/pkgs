// Package database is the SQL storage repositories depend on, whatever the engine: a [DB] over
// database/sql that runs [qb.Statement]s, puts transactions in the context, and turns every engine
// error into a fault of module 904, so a repository never sees a driver.
//
// An engine module (database/sqlite, database/postgres) opens the connection and calls [New] with its
// [Dialect]; repositories receive the *DB and never call New.
//
//	func (r *OrderSQLRepository) Find(ctx context.Context, id int64) (*Order, error) {
//		var o Order
//		err := r.db.QueryRow(ctx, getOrder, qb.M{"id": id}).Scan(&o.ID, &o.UserID, &o.Status, &o.Version)
//		if err != nil {
//			return nil, r.db.Wrap(err, "op", "OrderSQLRepository.Find", "orderID", id)
//		}
//		return &o, nil
//	}
//
// The statements run, and the errors they return, are the engine's own: Wrap is the one place that
// classifies them, so a repository wraps every error it gets from a DB.
//
// [DB.InTx] runs a function in a transaction that rides in the context it hands the function; every
// statement run with that context joins it, and one run with another context does not.
//
// [Migrate] applies the NNNN_<name>.up.sql files of an embedded directory in order, and
// [MigrationStatus] lists them; both belong to a program's migration command, never to its startup.
package database
