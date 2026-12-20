package db

import "strings"

type sqlToken struct {
	text   string
	quoted bool
	isDot  bool
	isSemi bool
}

func isIdentStart(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || b == '_' || b >= 0x80
}

func isIdentContinue(b byte) bool {
	return isIdentStart(b) || (b >= '0' && b <= '9')
}

// matchDollarQuoteTag checks whether sql[pos:] begins a PostgreSQL dollar-quote delimiter
// (`$$` or `$tag$`), returning the delimiter and true when valid.
func matchDollarQuoteTag(sql string, pos int) (string, bool) {
	if pos >= len(sql) || sql[pos] != '$' {
		return "", false
	}
	if pos > 0 && (isIdentContinue(sql[pos-1]) || sql[pos-1] == '$') {
		return "", false
	}
	if pos+1 < len(sql) && sql[pos+1] == '$' {
		return "$$", true
	}
	if pos+1 >= len(sql) || !isIdentStart(sql[pos+1]) {
		return "", false
	}
	end := pos + 2
	for end < len(sql) && isIdentContinue(sql[end]) {
		end++
	}
	if end < len(sql) && sql[end] == '$' {
		return sql[pos : end+1], true
	}
	return "", false
}

// skipComment advances past a `-- ...` line comment or nested `/* ... */` block comment at pos.
// When a line comment is consumed and onLineComment is non-nil, its body (after `--`) is passed.
func skipComment(sql string, pos int, onLineComment func(body string)) (next int, matched bool) {
	if pos+1 >= len(sql) {
		return pos, false
	}
	if sql[pos] == '-' && sql[pos+1] == '-' {
		i := pos + 2
		start := i
		for i < len(sql) && sql[i] != '\n' {
			i++
		}
		if onLineComment != nil {
			onLineComment(sql[start:i])
		}
		return i, true
	}
	if sql[pos] == '/' && sql[pos+1] == '*' {
		depth := 1
		i := pos + 2
		for i < len(sql) && depth > 0 {
			if i+1 < len(sql) && sql[i] == '/' && sql[i+1] == '*' {
				depth++
				i += 2
			} else if i+1 < len(sql) && sql[i] == '*' && sql[i+1] == '/' {
				depth--
				i += 2
			} else {
				i++
			}
		}
		return i, true
	}
	return pos, false
}

// skipStringLiteral advances past a standard `'...'`, PostgreSQL `E'...'`, or dollar-quoted
// (`$$...$$` / `$tag$...$tag$`) string literal starting at pos.
func skipStringLiteral(sql string, pos int) (next int, matched bool) {
	ch := sql[pos]
	// PostgreSQL E'...' escaped string literal.
	if (ch == 'E' || ch == 'e') && pos+1 < len(sql) && sql[pos+1] == '\'' && (pos == 0 || !isIdentContinue(sql[pos-1])) {
		i := pos + 2
		for i < len(sql) {
			if sql[i] == '\\' && i+1 < len(sql) {
				i += 2
				continue
			}
			if sql[i] == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i += 2
					continue
				}
				return i + 1, true
			}
			i++
		}
		return i, true
	}
	if ch == '\'' {
		i := pos + 1
		for i < len(sql) {
			if sql[i] == '\'' {
				if i+1 < len(sql) && sql[i+1] == '\'' {
					i += 2
					continue
				}
				return i + 1, true
			}
			i++
		}
		return i, true
	}
	if ch == '$' {
		if tag, ok := matchDollarQuoteTag(sql, pos); ok {
			i := pos + len(tag)
			if idx := strings.Index(sql[i:], tag); idx >= 0 {
				return i + idx + len(tag), true
			}
			return len(sql), true
		}
	}
	return pos, false
}

// readDoubleQuotedIdent reads a `"..."` identifier starting at pos, unescaping `""` -> `"`.
func readDoubleQuotedIdent(sql string, pos int) (ident string, next int) {
	i := pos + 1
	var sb strings.Builder
	for i < len(sql) {
		if sql[i] == '"' {
			if i+1 < len(sql) && sql[i+1] == '"' {
				sb.WriteByte('"')
				i += 2
				continue
			}
			return sb.String(), i + 1
		}
		sb.WriteByte(sql[i])
		i++
	}
	return sb.String(), i
}

// isNoTransactionComment reports whether a `-- ...` line comment body is the explicit
// `+migrate no-transaction` directive.
func isNoTransactionComment(commentBody string) bool {
	trimmed := strings.ToLower(strings.TrimSpace(commentBody))
	if trimmed == "+migrate no-transaction" {
		return true
	}
	return strings.HasPrefix(trimmed, "+migrate no-transaction ") ||
		strings.HasPrefix(trimmed, "+migrate no-transaction\t")
}

// isNonTransactionalMigration reports whether sql must run outside a transaction block:
// either because it carries a `-- +migrate no-transaction` comment directive or because
// it contains top-level `CREATE [UNIQUE] INDEX CONCURRENTLY`, `DROP INDEX CONCURRENTLY`,
// or `REINDEX ... CONCURRENTLY` DDL.
func isNonTransactionalMigration(sql string) bool {
	var stmtTokens []string
	checkStmt := func() bool {
		if len(stmtTokens) == 0 {
			return false
		}
		if len(stmtTokens) >= 3 && stmtTokens[0] == "CREATE" && stmtTokens[1] == "INDEX" && stmtTokens[2] == "CONCURRENTLY" {
			return true
		}
		if len(stmtTokens) >= 4 && stmtTokens[0] == "CREATE" && stmtTokens[1] == "UNIQUE" && stmtTokens[2] == "INDEX" && stmtTokens[3] == "CONCURRENTLY" {
			return true
		}
		if len(stmtTokens) >= 3 && stmtTokens[0] == "DROP" && stmtTokens[1] == "INDEX" && stmtTokens[2] == "CONCURRENTLY" {
			return true
		}
		if stmtTokens[0] == "REINDEX" {
			for _, tok := range stmtTokens[1:] {
				if tok == "CONCURRENTLY" {
					return true
				}
			}
		}
		return false
	}

	hasDirective := false
	tokens := scanSQLTokens(sql, func(lineComment string) {
		if isNoTransactionComment(lineComment) {
			hasDirective = true
		}
	})
	if hasDirective {
		return true
	}
	for _, tok := range tokens {
		if tok.isSemi {
			if checkStmt() {
				return true
			}
			stmtTokens = stmtTokens[:0]
			continue
		}
		if !tok.quoted && !tok.isDot {
			stmtTokens = append(stmtTokens, strings.ToUpper(tok.text))
		}
	}
	return checkStmt()
}

// extractConcurrentIndexTarget parses `CREATE [UNIQUE] INDEX CONCURRENTLY [IF NOT EXISTS] [schema.]name ON ...`
// and returns the PostgreSQL-normalized schema and index name. Returns ok=false for unnamed indexes or other DDL.
func extractConcurrentIndexTarget(stmt string) (schema, name string, ok bool) {
	tokens := scanSQLTokens(stmt, nil)
	i := 0
	matchWord := func(word string) bool {
		if i < len(tokens) && !tokens[i].quoted && !tokens[i].isDot && !tokens[i].isSemi && strings.EqualFold(tokens[i].text, word) {
			i++
			return true
		}
		return false
	}
	if !matchWord("CREATE") {
		return "", "", false
	}
	matchWord("UNIQUE")
	if !matchWord("INDEX") || !matchWord("CONCURRENTLY") {
		return "", "", false
	}
	if matchWord("IF") {
		if !matchWord("NOT") || !matchWord("EXISTS") {
			return "", "", false
		}
	}
	if i >= len(tokens) || tokens[i].isDot || tokens[i].isSemi {
		return "", "", false
	}
	if !tokens[i].quoted && strings.EqualFold(tokens[i].text, "ON") {
		return "", "", false
	}
	readIdent := func() (string, bool) {
		if i >= len(tokens) || tokens[i].isDot || tokens[i].isSemi {
			return "", false
		}
		tok := tokens[i]
		i++
		if tok.quoted {
			return tok.text, tok.text != ""
		}
		return strings.ToLower(tok.text), tok.text != ""
	}
	first, ok := readIdent()
	if !ok {
		return "", "", false
	}
	if i < len(tokens) && tokens[i].isDot {
		i++
		second, ok := readIdent()
		if !ok {
			return "", "", false
		}
		schema, name = first, second
	} else {
		name = first
	}
	if !matchWord("ON") {
		return "", "", false
	}
	return schema, name, true
}

// splitSQLStatements splits a PostgreSQL SQL script into individual non-empty statements,
// respecting single-quoted strings (including E'...'), double-quoted identifiers,
// dollar-quoted strings ($$...$$ and $tag$...$tag$), `--` comments, and nested `/* ... */` comments.
func splitSQLStatements(sql string) []string {
	var stmts []string
	start := 0
	hasCode := false

	for i := 0; i < len(sql); {
		if next, ok := skipComment(sql, i, nil); ok {
			i = next
			continue
		}
		ch := sql[i]
		if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '\f' {
			i++
			continue
		}
		if ch == ';' {
			if hasCode {
				if s := strings.TrimSpace(sql[start:i]); s != "" {
					stmts = append(stmts, s)
				}
			}
			i++
			start = i
			hasCode = false
			continue
		}
		hasCode = true
		if next, ok := skipStringLiteral(sql, i); ok {
			i = next
			continue
		}
		if ch == '"' {
			_, i = readDoubleQuotedIdent(sql, i)
			continue
		}
		i++
	}

	if hasCode {
		if s := strings.TrimSpace(sql[start:]); s != "" {
			stmts = append(stmts, s)
		}
	}
	return stmts
}

// scanSQLTokens extracts top-level identifier/keyword/dot/semicolon tokens outside comments
// and string literals, invoking onLineComment for each `-- ...` comment body when non-nil.
func scanSQLTokens(sql string, onLineComment func(body string)) []sqlToken {
	var out []sqlToken
	for i := 0; i < len(sql); {
		if next, ok := skipComment(sql, i, onLineComment); ok {
			i = next
			continue
		}
		ch := sql[i]
		if ch == ';' {
			out = append(out, sqlToken{text: ";", isSemi: true})
			i++
			continue
		}
		if ch == '.' {
			out = append(out, sqlToken{text: ".", isDot: true})
			i++
			continue
		}
		if next, ok := skipStringLiteral(sql, i); ok {
			i = next
			continue
		}
		if ch == '"' {
			ident, next := readDoubleQuotedIdent(sql, i)
			out = append(out, sqlToken{text: ident, quoted: true})
			i = next
			continue
		}
		if isIdentStart(ch) {
			wStart := i
			i++
			for i < len(sql) && (isIdentContinue(sql[i]) || sql[i] == '$') {
				i++
			}
			out = append(out, sqlToken{text: sql[wStart:i]})
			continue
		}
		i++
	}
	return out
}
