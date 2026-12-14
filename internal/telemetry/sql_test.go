package telemetry

import (
	"testing"

	"github.com/gkampitakis/go-snaps/snaps"
)

func TestSanitizeSQL(t *testing.T) {
	cases := []struct {
		name         string
		query        string
		doubleQuoted bool
	}{
		{"strings and numbers", `select * from "users" where "email" = 'taylor@laravel.com' and id = 42`, false},
		{"placeholders and identifiers with digits", `select * from t1 where a = $1 and b = ? and c = :name and d = @p2`, false},
		{"escaped, prefixed and numeric literals", `select 'it''s', 'a\'b', 1.5e-3, .5, 0x1F, 0b101, X'ff', E'\n', N'ü' from dual`, false},
		{"dollar quoted strings", `select $$secret$$, $body$it's$body$, $1::int`, false},
		{"mysql double quoted strings", "select `secret` from `app`.`t` where x = \"secret\"", true},
		{"comments keep their text", `select "secret" from t -- don't 'leak'` + "\nwhere x = 'y' /* it's */", false},
		{"unterminated string", `select 'unterminated`, false},
		{"unterminated comment", `select 1 /* open`, false},
		{"arithmetic", `update posts set votes = votes + 1 where id = 7`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := SanitizeSQL(c.query, c.doubleQuoted)
			snaps.MatchSnapshot(t, got, ok)
		})
	}
}
