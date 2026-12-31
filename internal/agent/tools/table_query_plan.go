package tools

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

type tableQueryPlan struct {
	statement string
	args      []any
	labels    []string
	limit     int
}

// Compile only the operations in TableQuery. DuckDB sees positional source
// aliases (c0, c1, ...), never spreadsheet headers or model-supplied labels.
// Labels are attached to the result in Go. Filter values are parameters.
func compileTableQuery(schema *TableSchema, q TableQuery) (*tableQueryPlan, error) {
	if len(q.Where) > 20 || len(q.Fields) > 50 || len(q.GroupBy) > 3 || len(q.Aggregates) > 10 || len(q.OrderBy) > 3 {
		return nil, errors.New("at most 20 filters, 50 fields, 3 groups, 10 aggregates and 3 ordering fields")
	}
	if q.Limit < 0 || q.Limit > 200 || q.Offset < 0 {
		return nil, errors.New("limit must be at most 200 and pagination cannot be negative")
	}
	if q.Limit == 0 {
		q.Limit = 50
	}
	if len(schema.Columns) == 0 {
		return nil, errors.New("table has no columns")
	}
	aliases := make([]string, len(schema.Columns))
	fields := make(tableColumns, len(schema.Columns))
	for i, col := range schema.Columns {
		aliases[i] = "c" + strconv.Itoa(i)
		fields[col.Name] = "src." + aliases[i]
	}
	projection, err := q.project(schema, fields)
	if err != nil {
		return nil, err
	}
	plan := &tableQueryPlan{labels: projection.labels, args: projection.args, limit: q.Limit}
	var conditions []string
	for _, f := range q.Where {
		col, err := fields.resolve(f.Field)
		if err != nil {
			return nil, err
		}
		expr, err := f.predicate(col)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, expr)
		if f.Value != nil {
			plan.args = append(plan.args, *f.Value)
		}
	}
	orders, err := projection.order(q.OrderBy)
	if err != nil {
		return nil, err
	}

	var sql strings.Builder
	fmt.Fprintf(&sql, `SELECT %s FROM "%s" AS src(%s)`,
		strings.Join(projection.expressions, ", "),
		strings.ReplaceAll(schema.TableName, `"`, `""`),
		strings.Join(aliases, ", "))
	if len(conditions) > 0 {
		sql.WriteString(" WHERE " + strings.Join(conditions, " AND "))
	}
	if len(projection.groups) > 0 {
		sql.WriteString(" GROUP BY " + strings.Join(projection.groups, ", "))
	}
	if len(orders) > 0 {
		sql.WriteString(" ORDER BY " + strings.Join(orders, ", "))
	}
	sql.WriteString(" LIMIT ? OFFSET ?")
	plan.args = append(plan.args, q.Limit+1, q.Offset)
	plan.statement = sql.String()
	return plan, nil
}

// tableColumns maps exact header text to server-generated positional aliases.
type tableColumns map[string]string

func (fields tableColumns) resolve(name string) (string, error) {
	col, ok := fields[name]
	if !ok {
		return "", fmt.Errorf("unknown field %q; check the exact column names", name)
	}
	return col, nil
}

// Projection positions are one-based, as used by GROUP BY and ORDER BY.
type tableProjection struct {
	expressions []string
	labels      []string
	positions   map[string]int
	groups      []string
	grouped     bool
	args        []any
}

func (q TableQuery) project(schema *TableSchema, fields tableColumns) (*tableProjection, error) {
	p := &tableProjection{positions: make(map[string]int)}
	add := func(label, expression string) error {
		if strings.TrimSpace(label) == "" || p.positions[label] != 0 {
			return fmt.Errorf("invalid or duplicate result field %q", label)
		}
		p.expressions = append(p.expressions, expression)
		p.labels = append(p.labels, label)
		p.positions[label] = len(p.expressions)
		return nil
	}

	p.grouped = len(q.GroupBy) > 0 || len(q.Aggregates) > 0
	if p.grouped && len(q.Fields) != 0 {
		return nil, errors.New("use group_by instead of fields for aggregate queries")
	}
	if !p.grouped && len(q.Fields) == 0 {
		for _, c := range schema.Columns {
			q.Fields = append(q.Fields, c.Name)
		}
	}
	for _, name := range q.Fields {
		col, err := fields.resolve(name)
		if err != nil {
			return nil, err
		}
		if err := add(name, col); err != nil {
			return nil, err
		}
	}
	for _, g := range q.GroupBy {
		col, err := fields.resolve(g.Field)
		if err != nil {
			return nil, err
		}
		switch g.Bucket {
		case "":
		case "day", "week", "month", "year":
			p.args = append(p.args, g.Bucket)
			col = "strftime(date_trunc(?, CAST(" + col + " AS TIMESTAMP)), '%Y-%m-%d')"
		default:
			return nil, errors.New("bucket must be day, week, month or year")
		}
		if err := add(g.Field, col); err != nil {
			return nil, err
		}
		p.groups = append(p.groups, strconv.Itoa(len(p.expressions)))
	}
	if p.grouped && len(q.Aggregates) == 0 {
		q.Aggregates = []TableAggregate{{Fn: "count"}}
	}
	for _, a := range q.Aggregates {
		col := "*"
		if a.Fn != "count" || a.Field != "" {
			var err error
			col, err = fields.resolve(a.Field)
			if err != nil {
				return nil, err
			}
		}
		expression, err := a.expression(col)
		if err != nil {
			return nil, err
		}
		if a.As == "" {
			a.As = a.Fn
			if a.Field != "" {
				a.As += "_" + a.Field
			}
		}
		if err := add(a.As, expression); err != nil {
			return nil, err
		}
	}

	return p, nil
}

func (p *tableProjection) order(requested []TableOrder) ([]string, error) {
	var orders []string
	for _, order := range requested {
		pos := p.positions[order.Field]
		if pos == 0 {
			return nil, fmt.Errorf("order_by field %q must be a result field", order.Field)
		}
		expr := strconv.Itoa(pos)
		if order.Numeric && (!p.grouped || pos <= len(p.groups)) {
			expr = tableNumber(p.expressions[pos-1])
		}
		switch order.Dir {
		case "", "asc":
			expr += " ASC"
		case "desc":
			expr += " DESC"
		default:
			return nil, errors.New("order direction must be asc or desc")
		}
		orders = append(orders, expr+" NULLS LAST")
	}
	// Break ties consistently across pages. Group keys uniquely identify
	// each group. Detail rows use their position in the loaded snapshot.
	if !p.grouped {
		orders = append(orders, "src.rowid")
	} else {
		orders = append(orders, p.groups...)
	}
	return orders, nil
}

// CSV and Excel are loaded as VARCHAR. Invalid non-empty cells should fail
// the query, rather than silently disappearing from totals.
func tableNumber(expr string) string {
	return "CAST(NULLIF(trim(" + expr + "), '') AS DECIMAL(38,10))"
}

func (a TableAggregate) expression(col string) (string, error) {
	switch a.Fn {
	case "count":
		return "count(" + col + ")", nil
	case "count_distinct":
		return "count(DISTINCT " + col + ")", nil
	case "sum":
		return "sum(" + tableNumber(col) + ")", nil
	case "avg":
		return "avg(" + tableNumber(col) + ")", nil
	case "min":
		return "min(" + tableNumber(col) + ")", nil
	case "max":
		return "max(" + tableNumber(col) + ")", nil
	case "share_pct":
		sum := "sum(" + tableNumber(col) + ")"
		return "round(100.0 * " + sum + " / nullif(sum(" + sum + ") OVER (), 0), 2)", nil
	default:
		return "", errors.New("unsupported aggregate function")
	}
}

func (f TableFilter) predicate(col string) (string, error) {
	if f.Op == "is_null" || f.Op == "not_null" {
		if f.Value != nil || f.Numeric {
			return "", errors.New("null checks take neither value nor numeric")
		}
		if f.Op == "is_null" {
			return col + " IS NULL", nil
		}
		return col + " IS NOT NULL", nil
	}
	if f.Value == nil {
		return "", errors.New("filter requires a literal string value")
	}
	if f.Op == "contains" || f.Op == "starts_with" {
		if f.Numeric {
			return "", errors.New("text matching cannot use numeric comparison")
		}
		if f.Op == "contains" {
			return "contains(" + col + ", ?)", nil
		}
		return "starts_with(" + col + ", ?)", nil
	}
	op, ok := map[string]string{
		"eq": "=", "ne": "<>", "gt": ">", "gte": ">=", "lt": "<", "lte": "<=",
	}[f.Op]
	if !ok {
		return "", errors.New("unsupported comparison operator")
	}
	if f.Numeric {
		return tableNumber(col) + " " + op + " CAST(? AS DECIMAL(38,10))", nil
	}
	return col + " " + op + " ?", nil
}
