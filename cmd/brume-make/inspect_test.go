package main

import (
	"os"
	"strings"
	"testing"
)

func TestInspectModel(t *testing.T) {
	path := t.TempDir() + "/model.go"
	if err := os.WriteFile(path, []byte("package app\ntype Item struct{ ID int; Email string `gorm:\"size:80;not null;unique\"`; Secret string; Active bool }"), 0600); err != nil {
		t.Fatal(err)
	}
	fields, e := inspect("-model", path, "Item")
	if e != nil || strings.Join(fields, ",") != "email:email:required:unique:max=80,active:bool" {
		t.Fatal(fields, e)
	}
}

func TestInspectSQLMetadata(t *testing.T) {
	path := t.TempDir() + "/columns.json"
	if err := os.WriteFile(path, []byte(`[{"table_name":"items","column_name":"label","data_type":"character varying","is_nullable":"NO","character_maximum_length":50},{"table_name":"items","column_name":"starts","data_type":"timestamp"},{"table_name":"items","column_name":"secret","data_type":"text"}]`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"-postgres", "-mysql"} {
		cols, err := inspect(mode, path, "items")
		if err != nil || strings.Join(cols, ",") != "label:text:required:max=50,starts:datetime" {
			t.Fatal(cols, err)
		}
	}
}

func TestLiveMetadataClients(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	row := `{"table_name":"orders","column_name":"title","data_type":"varchar","character_maximum_length":35,"is_nullable":"NO"}`
	for client, output := range map[string]string{"psql": "[" + row + "]", "mysql": row} {
		script := "#!/bin/sh\ncase \"$*\" in *READ?ONLY*information_schema.columns*orders*ROLLBACK*) echo '" + output + "' ;; *) exit 1;; esac\n"
		if err := os.WriteFile(dir+"/"+client, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"-live-mysql", "-live-postgres"} {
		got, err := inspect(mode, "shop", "orders")
		if err != nil || len(got) != 1 || got[0] != "title:text:required:max=35" {
			t.Fatal(mode, got, err)
		}
		if _, err = inspect(mode, "unexpected schema", "orders"); err == nil {
			t.Fatal("invalid schema")
		}
	}
}

func TestInspectGeneratedAndDefaultMetadata(t *testing.T) {
	path := t.TempDir() + "/columns.json"
	data := `[
 {"table_name":"orders","column_name":"uid","data_type":"bigint","column_key":"PRI"},
 {"table_name":"orders","column_name":"serial_num","data_type":"bigint","is_identity":"YES"},
 {"table_name":"orders","column_name":"doubled","data_type":"numeric","is_generated":"ALWAYS"},
 {"table_name":"orders","column_name":"computed","data_type":"varchar","extra":"VIRTUAL GENERATED"},
 {"table_name":"orders","column_name":"computed2","data_type":"varchar","extra":"STORED GENERATED"},
 {"table_name":"orders","column_name":"starts","data_type":"timestamp","extra":"DEFAULT_GENERATED","is_nullable":"NO","column_default":"CURRENT_TIMESTAMP"},
 {"table_name":"orders","column_name":"enabled","data_type":"tinyint","column_type":"tinyint(1)"},
 {"table_name":"orders","column_name":"email","data_type":"varchar","column_key":"UNI","character_maximum_length":90,"is_nullable":"NO"},
 {"table_name":"orders","column_name":"locale","data_type":"character","character_maximum_length":2,"column_key":"MUL"},
 {"table_name":"others","column_name":"other","data_type":"text"}
 ]`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"-postgres", "-mysql"} {
		fields, err := inspect(mode, path, "orders")
		if err != nil || strings.Join(fields, ",") != "starts:datetime,enabled:bool,email:email:required:unique:max=90,locale:text:max=2" {
			t.Fatal(fields, err)
		}
	}
}

func TestScaffoldInferredSecrets(t *testing.T) {
	for _, name := range []string{"api_key", "private_key", "APIKey", "PrivateKey", "billing_api_key", "rsa_private_key_pem"} {
		if spec := infer(name, "text", true, true); spec != "" {
			t.Errorf("inferred %q", spec)
		}
	}
	path := t.TempDir() + "/model.go"
	if err := os.WriteFile(path, []byte("package app\ntype Item struct{ Name string; APIKey string `gorm:\"column:display\"`; PrivateKey string; Other string `gorm:\"column:api_key\"` }"), 0600); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	if err := run([]string{"-out", "generated", "-with", allFeatures, "admin", "Products", "-model", path, "Item"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"display", "private_key", "api_key"} {
		if strings.Contains(out.String(), key) {
			t.Fatal(key)
		}
	}
	out.Reset()
	if err := run([]string{"admin", "Products", "api_key:text", "private_key:text"}, &out); err != nil || !strings.Contains(out.String(), `f.Text("api_key"`) || !strings.Contains(out.String(), `f.Text("private_key"`) {
		t.Fatal(err, out.String())
	}
}
