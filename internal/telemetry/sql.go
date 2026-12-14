package telemetry

import (
	"log/slog"

	"github.com/DataDog/go-sqllexer"
)

// SQL is a query's text for a framework log line, which logs it as written
// and exports it as a span event sanitized as a span's db.query.text is.
type SQL struct {
	Text string
	// DoubleQuotedStrings is set for MySQL, which reads "..." as a string
	// rather than an identifier.
	DoubleQuotedStrings bool
}

// LogValue returns the query as written, for the application's logs.
func (q SQL) LogValue() slog.Value { return slog.StringValue(q.Text) }

// SanitizeSQL returns query with each literal replaced by ?: quoted
// strings, including PostgreSQL's E'…' and dollar-quoted strings, numbers,
// and hex and binary literals. Placeholders, identifiers, keywords, and
// comments stay as written. doubleQuoted reads "…" as a string, as MySQL
// does, rather than an identifier. It reports false when it can't read
// query, such as for an unterminated string, so the span leaves it out.
func SanitizeSQL(query string, doubleQuoted bool) (string, bool) {
	var dbms sqllexer.DBMSType
	if doubleQuoted {
		dbms = sqllexer.DBMSMySQL
	}
	lexer := sqllexer.New(query, sqllexer.WithDBMS(dbms))
	for token := lexer.Scan(); token.Type != sqllexer.EOF; token = lexer.Scan() {
		if token.Type == sqllexer.ERROR || token.Type == sqllexer.INCOMPLETE_STRING {
			return "", false
		}
	}

	return obfuscator.Obfuscate(query, sqllexer.WithDBMS(dbms)), true
}

var obfuscator = sqllexer.NewObfuscator(sqllexer.WithReplaceDigits(false))
