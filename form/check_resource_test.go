package form

import "testing"

func TestCheckResource(t *testing.T) {
	f := New("members")
	f.Text("name", "Name")
	if err := f.CheckResource(); err != nil {
		t.Fatal(err)
	}
	f.Password("password", "Password")
	if f.CheckResource() == nil {
		t.Fatal("accepted a password without a hash function")
	}
}
