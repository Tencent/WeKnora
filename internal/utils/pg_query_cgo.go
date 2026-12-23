//go:build cgo

package utils

import (
	"errors"

	pg_query "github.com/pganalyze/pg_query_go/v6"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func parsePostgreSQL(sql string) (*pg_query.ParseResult, error) {
	return pg_query.Parse(sql)
}

// Only execute the statement we authorized. The deparser can emit an identifier
// without its original quotes, changing the query after validation and scoping.
// Compare with the rewritten tree, including every injected access predicate.
func deparsePostgreSQL(tree *pg_query.ParseResult) (string, error) {
	sql, err := pg_query.Deparse(tree)
	if err != nil {
		return "", err
	}
	actual, err := parsePostgreSQL(sql)
	if err != nil || len(actual.Stmts) != 1 {
		return "", errors.New("cannot verify rewritten SQL")
	}
	expected := proto.Clone(tree).(*pg_query.ParseResult)
	if normalizeSQLTree(expected) != nil || normalizeSQLTree(actual) != nil || !proto.Equal(expected, actual) {
		return "", errors.New("rewritten SQL changed the authorized statement")
	}
	return sql, nil
}

// Source offsets move when SQL is formatted. PostgreSQL may also flatten
// adjacent ANDs or ORs when parsing predicates assembled from separate trees.
// Preserve operand order and all other fields, including identifier spelling.
func normalizeSQLTree(tree *pg_query.ParseResult) error {
	return walkSQLMessages(tree.ProtoReflect(), func(m protoreflect.Message) error {
		for _, name := range []protoreflect.Name{"location", "stmt_location", "stmt_len"} {
			if f := m.Descriptor().Fields().ByName(name); f != nil && f.Kind() == protoreflect.Int32Kind {
				m.Clear(f)
			}
		}
		b, ok := m.Interface().(*pg_query.BoolExpr)
		if !ok || (b.Boolop != pg_query.BoolExprType_AND_EXPR && b.Boolop != pg_query.BoolExprType_OR_EXPR) {
			return nil
		}
		args := make([]*pg_query.Node, 0, len(b.Args))
		for _, arg := range b.Args {
			if nested := arg.GetBoolExpr(); nested != nil && nested.Boolop == b.Boolop {
				args = append(args, nested.Args...)
			} else {
				args = append(args, arg)
			}
		}
		b.Args = args
		return nil
	})
}
