package multitable

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/future-props-lab/fpl-core/packages/go/toolkit/sqlite"
)

func TestSQLQueriesMatchProviderSQLiteOracle(t *testing.T) {
	raw, err := os.ReadFile("testdata/python-query.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name         string
		Table, Query json.RawMessage
		Records      []Record
		Valid        bool
		IDs          []string
		Total        int64
		Groups       map[string]int64
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	os.Chmod(root, 0700)
	db, err := sqlite.Create(ctx, filepath.Join(root, "query.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE thought_data_records(id TEXT PRIMARY KEY,table_id TEXT NOT NULL,position INTEGER NOT NULL,"values" JSON NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, r := range cases[0].Records {
		values, _ := json.Marshal(r.Values)
		if _, err := db.Exec(`INSERT INTO thought_data_records VALUES(?,?,?,?)`, r.ID, "table", int64(r.Position), string(values)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO thought_data_records VALUES('foreign','different',0,'{"name":"never visible"}')`); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			table, err := DecodeTable(c.Table)
			if err != nil {
				t.Fatal(err)
			}
			query, err := DecodeQuery(c.Query)
			if err != nil {
				t.Fatal(err)
			}
			compiled, err := CompileQuery(table, query)
			if c.Valid != (err == nil) {
				t.Fatalf("valid=%v error=%v", c.Valid, err)
			}
			if err != nil {
				return
			}
			var total int64
			if err := db.QueryRow(`SELECT count(*) FROM thought_data_records WHERE `+compiled.Where, compiled.Args...).Scan(&total); err != nil {
				t.Fatal(err)
			}
			if total != c.Total {
				t.Fatalf("total got %d expected %d", total, c.Total)
			}
			rows, err := db.Query(`SELECT id FROM thought_data_records WHERE `+compiled.Where+` ORDER BY `+compiled.Order+` LIMIT `+strconv.FormatInt(int64(query.Limit), 10)+` OFFSET `+strconv.FormatInt(int64(query.Offset), 10), compiled.Args...)
			if err != nil {
				t.Fatal(err)
			}
			ids := []string{}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					t.Fatal(err)
				}
				ids = append(ids, id)
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(ids, c.IDs) {
				t.Fatalf("order got %v expected %v", ids, c.IDs)
			}
			groups := map[string]int64{}
			if compiled.Group != "" {
				rows, err := db.Query(`SELECT `+compiled.Group+`,count(*) FROM thought_data_records WHERE `+compiled.Where+` GROUP BY `+compiled.Group, compiled.Args...)
				if err != nil {
					t.Fatal(err)
				}
				for rows.Next() {
					var key any
					var count int64
					if err := rows.Scan(&key, &count); err != nil {
						t.Fatal(err)
					}
					text := ""
					switch v := key.(type) {
					case string:
						text = v
					case int64:
						text = strconv.FormatInt(v, 10)
					case float64:
						text = strconv.FormatFloat(v, 'f', -1, 64)
					case nil:
					default:
						t.Fatal(key)
					}
					groups[text] = count
				}
				err = rows.Err()
				rows.Close()
				if err != nil {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(groups, c.Groups) {
				t.Fatalf("groups got %v expected %v", groups, c.Groups)
			}
		})
	}
}
