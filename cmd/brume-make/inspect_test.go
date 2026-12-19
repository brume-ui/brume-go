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
		script := "#!/bin/sh\ncase \"$*\" in *information_schema.columns*orders*) echo '" + output + "' ;; *) exit 1;; esac\n"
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
