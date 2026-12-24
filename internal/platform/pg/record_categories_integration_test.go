//go:build integration

package pg_test

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"sautihealth.com/sauti/internal/platform/pg"
	"sautihealth.com/sauti/internal/platform/pg/pgtest"
)

type recordRegister struct {
	Stores map[string]storeRegister `yaml:"stores"`
}

type storeRegister struct {
	Schema string                   `yaml:"schema"`
	Tables map[string]tableRegister `yaml:"tables"`
}

type tableRegister struct {
	Category  string   `yaml:"category"`
	DPOStatus string   `yaml:"dpo_status"`
	Columns   []string `yaml:"columns"`
}

func TestRecordCategoriesMatchMigratedSchema(t *testing.T) {
	c := pgtest.Cluster(t)
	live := dumpLiveSchema(t, c)
	root := filepath.Join("..", "..", "..")
	path := filepath.Join(root, "governance", "record-categories.yaml")
	if os.Getenv("UPDATE_RECORD_CATEGORIES") == "1" {
		if err := writeRegister(path, live); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var reg recordRegister
	if err := yaml.Unmarshal(raw, &reg); err != nil {
		t.Fatal(err)
	}
	var problems []string
	for store, liveStore := range live.Stores {
		got, ok := reg.Stores[store]
		if !ok {
			problems = append(problems, "register missing store "+store)
			continue
		}
		for table, cols := range liveStore.Tables {
			entry, ok := got.Tables[table]
			if !ok {
				problems = append(problems, store+"."+table+" is absent from the DPO register")
				continue
			}
			want := map[string]bool{}
			for _, col := range entry.Columns {
				want[col] = true
			}
			for _, col := range cols.Columns {
				if !want[col] {
					problems = append(problems, store+"."+table+"."+col+" is absent from the DPO register")
				}
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		t.Fatalf("record-category register drift:\n%s", strings.Join(problems, "\n"))
	}
}

func dumpLiveSchema(t *testing.T, c *pgtest.TestCluster) recordRegister {
	t.Helper()
	out := recordRegister{Stores: map[string]storeRegister{}}
	schemas := map[pg.Store]string{
		pg.StoreOperational: "op",
		pg.StoreAudit:       "audit",
		pg.StoreAnalytic:    "analytic",
		pg.StoreLinkage:     "linkage",
		pg.StoreMedia:       "media",
	}
	for _, store := range pg.Stores() {
		conn := c.Owner(t, store)
		rows, err := conn.Query(pgtest.Context(t), `
			SELECT n.nspname, c.relname, a.attname
			  FROM pg_class c
			  JOIN pg_namespace n ON n.oid = c.relnamespace
			  JOIN pg_attribute a ON a.attrelid = c.oid
			 WHERE c.relkind IN ('r', 'p')
			   AND NOT c.relispartition
			   AND a.attnum > 0 AND NOT a.attisdropped
			   AND n.nspname IN ($1, 'public')
			 ORDER BY n.nspname, c.relname, a.attnum`, schemas[store])
		if err != nil {
			t.Fatal(err)
		}
		sr := storeRegister{Schema: schemas[store], Tables: map[string]tableRegister{}}
		for rows.Next() {
			var nsp, table, col string
			if err := rows.Scan(&nsp, &table, &col); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			key := table
			if nsp == "public" {
				key = "public." + table
			}
			tr := sr.Tables[key]
			tr.Category = "PENDING-DPO"
			tr.DPOStatus = "pending"
			tr.Columns = append(tr.Columns, col)
			sr.Tables[key] = tr
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		out.Stores[string(store)] = sr
	}
	return out
}

func writeRegister(path string, reg recordRegister) error {
	b, err := yaml.Marshal(reg)
	if err != nil {
		return err
	}
	header := []byte("# DPO record-category register (T-012, hard constraint 12).\n# PENDING-DPO marks categories the DPO has not yet signed. A migration that\n# adds a table or column absent from this file fails CI.\n")
	if err := os.WriteFile(path, append(header, b...), 0o644); err != nil {
		return err
	}
	base := map[string]any{"stores": map[string]any{}}
	stores := base["stores"].(map[string]any)
	for store, body := range reg.Stores {
		tables := map[string]any{}
		for name := range body.Tables {
			tables[name] = map[string]any{"baseline": true}
		}
		stores[store] = map[string]any{"tables": tables}
	}
	bb, err := yaml.Marshal(base)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(path), "record-categories.baseline.yaml"), bb, 0o644)
}
