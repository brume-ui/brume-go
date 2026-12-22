package dbtest

import "testing"

// A management form that names another row by ID is refused with a 422 on that field when
// the row does not exist, on create and on edit, and stores nothing.
func TestManagementReferenceDrivers(t *testing.T) {
	for _, d := range Dialects {
		t.Run(d.String(), func(t *testing.T) {
			p := newManagementPanel(t, d)
			type data = map[string]any
			const missing = "987654321"
			subject := "user_" + p.suffix
			role := p.create("roles", data{"title": "editor_" + p.suffix})
			admin := p.create("admins", data{"subject": subject, "role_id": role, "active": true})
			group := p.create("menus", data{"title": "group_" + p.suffix})
			rows := func() int {
				n := 0
				for _, q := range []string{
					"SELECT count(*) FROM brume_admins WHERE role_id=?", "SELECT count(*) FROM brume_grants WHERE role_id=?",
					"SELECT count(*) FROM brume_assignments WHERE role_id=?", "SELECT count(*) FROM brume_assignments WHERE admin_id=?",
					"SELECT count(*) FROM brume_menus WHERE parent_id=?",
				} {
					n += p.count(q, missing)
				}
				return n
			}
			for _, c := range []struct {
				method, path, field string
				values              data
			}{
				{"POST", "admins", "role_id", data{"subject": "other_" + p.suffix, "role_id": missing, "active": true}},
				{"PUT", "admins/" + admin, "role_id", data{"subject": subject, "role_id": missing, "active": true}},
				{"POST", "grants", "role_id", data{"role_id": missing, "resource": "orders", "ability": "view"}},
				{"POST", "assignments", "role_id", data{"admin_id": admin, "role_id": missing}},
				{"POST", "assignments", "admin_id", data{"admin_id": missing, "role_id": role}},
				{"POST", "menus", "parent_id", data{"title": "child_" + p.suffix, "parent_id": missing}},
				{"PUT", "menus/" + group, "parent_id", data{"title": "group_" + p.suffix, "parent_id": missing}},
			} {
				p.refused(p.send(422, c.method, c.path, data{"values": c.values}), c.field)
				if n := rows(); n != 0 {
					t.Fatalf("%s %s stored %d dangling rows", c.method, c.path, n)
				}
			}
			p.logged("update", "admins", admin, 0)

			// Existing rows are accepted, on create and on edit.
			other := p.create("roles", data{"title": "other_" + p.suffix})
			grant := p.create("grants", data{"role_id": role, "resource": "orders", "ability": "view"})
			assignment := p.create("assignments", data{"admin_id": admin, "role_id": other})
			p.send(200, "PUT", "admins/"+admin, data{"values": data{"subject": subject, "role_id": other, "active": true}})
			p.send(200, "PUT", "grants/"+grant, data{"values": data{"role_id": other, "resource": "orders", "ability": "view"}})
			p.send(200, "PUT", "assignments/"+assignment, data{"values": data{"admin_id": admin, "role_id": role}})
			p.refused(p.send(422, "PUT", "grants/"+grant, data{"values": data{"role_id": missing, "resource": "orders", "ability": "view"}}), "role_id")
			p.refused(p.send(422, "PUT", "assignments/"+assignment, data{"values": data{"admin_id": missing, "role_id": role}}), "admin_id")
		})
	}
}
