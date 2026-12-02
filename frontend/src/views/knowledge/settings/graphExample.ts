import type { Node, Relation } from '@/api/initialization'

export const MAX_GRAPH_EXAMPLE_BYTES = 256 * 1024

export interface GraphExample {
  text: string
  tags: string[]
  nodes: Node[]
  relations: Relation[]
}

export type GraphExampleErrorCode = 'invalidJson' | 'invalidShape' | 'invalidReferences' | 'tooLarge'

export class GraphExampleError extends Error {
  constructor(readonly code: GraphExampleErrorCode) {
    super(code)
  }
}

const record = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value)
const nonempty = (value: unknown): value is string => typeof value === 'string' && value.trim().length > 0

// Only copy declarative example fields. Configuration flags, extra properties
// and executable JavaScript are never applied to the editor or evaluated.
function validateExample(value: unknown): GraphExample {
  if (!record(value) || !nonempty(value.text) || !Array.isArray(value.tags) || !value.tags.length ||
      !value.tags.every(nonempty) || !Array.isArray(value.nodes) || !value.nodes.length ||
      !Array.isArray(value.relations) || !value.relations.length) {
    throw new GraphExampleError('invalidShape')
  }
  if (value.text.length > 5000 || value.tags.length > 50 || value.nodes.length > 100 || value.relations.length > 200) {
    throw new GraphExampleError('tooLarge')
  }
  const names = new Set<string>()
  const nodes = value.nodes.map((node: unknown): Node => {
    if (!record(node) || !nonempty(node.name) ||
        (node.attributes !== undefined && (!Array.isArray(node.attributes) ||
          !node.attributes.every((attribute: unknown) => typeof attribute === 'string')))) {
      throw new GraphExampleError('invalidShape')
    }
    if (names.has(node.name)) throw new GraphExampleError('invalidReferences')
    names.add(node.name)
    return { name: node.name, attributes: node.attributes ? [...node.attributes as string[]] : [] }
  })
  const relations = value.relations.map((relation: unknown): Relation => {
    if (!record(relation) || !nonempty(relation.node1) || !nonempty(relation.node2) || !nonempty(relation.type)) {
      throw new GraphExampleError('invalidShape')
    }
    if (!names.has(relation.node1) || !names.has(relation.node2)) throw new GraphExampleError('invalidReferences')
    return { node1: relation.node1, node2: relation.node2, type: relation.type }
  })
  return { text: value.text, tags: [...value.tags], nodes, relations }
}

// JSON.parse accepts data, not JavaScript modules, assignments or function calls.
export function parseGraphExample(text: string): GraphExample {
  if (new Blob([text]).size > MAX_GRAPH_EXAMPLE_BYTES) throw new GraphExampleError('tooLarge')
  let value: unknown
  try {
    value = JSON.parse(text.replace(/^\uFEFF/, ''))
  } catch {
    throw new GraphExampleError('invalidJson')
  }
  return validateExample(value)
}

export function serializeGraphExample(example: GraphExample): string {
  const text = JSON.stringify(validateExample(example), null, 2)
  if (new Blob([text]).size > MAX_GRAPH_EXAMPLE_BYTES) throw new GraphExampleError('tooLarge')
  return text
}
