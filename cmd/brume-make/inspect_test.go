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
