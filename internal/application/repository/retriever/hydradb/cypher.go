package hydradb

import "strings"

// Queries stay inside the openCypher subset HydraDB actually runs:
// auto-commit only, one label per SET, explicit scalar properties, no CONTAINS,
// and relationship identity passed as id: row.rel. List values are rejected, so
// chunks, attributes, and semantic types are JSON strings.

func nodeUpsertCypher() string {
	return `
UNWIND $rows AS row
MERGE (n {id: row.id})
SET n:Entity, n.name = row.name, n.kb = row.kb, n.kg = row.kg, n.chunks = row.chunks, n.attributes = row.attributes`
}

func edgeUpsertCypher() string {
	return `
UNWIND $rows AS row
MATCH (s:Entity {id: row.src}), (d:Entity {id: row.dst})
MERGE (s)-[r:RELATED {id: row.rel}]->(d)
SET r.kinds = row.kinds`
}

func deleteNodesCypher() string {
	return `
UNWIND $ids AS row
MATCH (n {id: row.vertex})
DETACH DELETE n`
}

func readNodeCypher() string {
	return `
MATCH (n:Entity {id: $id})
RETURN n.chunks AS chunks, n.attributes AS attributes`
}

func readKindsCypher() string {
	return `
MATCH (s:Entity {id: $src})-[r:RELATED {id: $rel}]->(d:Entity {id: $dst})
RETURN r.kinds AS kinds`
}

func outgoingCypher() string {
	return "MATCH (n:Entity {id: $id})-[r:RELATED]->(m:Entity) " +
		"RETURN m.id AS id, m.name AS name, m.kb AS kb, m.kg AS kg, " +
		"m.chunks AS chunks, m.attributes AS attributes, r.kinds AS kinds"
}

func incomingCypher() string {
	return "MATCH (n:Entity {id: $id})<-[r:RELATED]-(m:Entity) " +
		"RETURN m.id AS id, m.name AS name, m.kb AS kb, m.kg AS kg, " +
		"m.chunks AS chunks, m.attributes AS attributes, r.kinds AS kinds"
}

func outgoingDegreeCypher() string {
	return `MATCH (n:Entity {id: $id})-[:RELATED]->(m) RETURN count(*) AS c`
}

func incomingDegreeCypher() string {
	return `MATCH (n:Entity {id: $id})<-[:RELATED]-(m) RETURN count(*) AS c`
}

func namespaceWhere(kbSet, knowledgeSet bool) (string, error) {
	parts := make([]string, 0, 2)
	if kbSet {
		parts = append(parts, "n.kb = $kb")
	}
	if knowledgeSet {
		parts = append(parts, "n.kg = $kg")
	}
	if len(parts) == 0 {
		return "", errEmptyNamespace
	}
	return strings.Join(parts, " AND "), nil
}

func scanCypher(where string, paged bool) string {
	page := ""
	if paged {
		page = " AND n.id > $after"
	}
	return "MATCH (n:Entity) WHERE " + where + page +
		" RETURN n.id AS id, n.name AS name, n.kb AS kb, n.kg AS kg, n.chunks AS chunks, " +
		"n.attributes AS attributes ORDER BY id LIMIT 1024"
}

func idScanCypher(where string) string {
	return "MATCH (n:Entity) WHERE " + where + " RETURN n.id AS id ORDER BY id LIMIT 1024"
}

func countNodesCypher(where string) string {
	return "MATCH (n:Entity) WHERE " + where + " RETURN count(*) AS c"
}

func countOutgoingCypher(where string) string {
	return "MATCH (n:Entity)-[:RELATED]->() WHERE " + where + " RETURN count(*) AS c"
}

func countIncomingCypher(where string) string {
	return "MATCH ()-[:RELATED]->(n:Entity) WHERE " + where + " RETURN count(*) AS c"
}
