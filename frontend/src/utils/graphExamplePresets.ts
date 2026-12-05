import type { Node, Relation } from '../api/initialization'

export const GRAPH_EXAMPLE_PRESET_IDS = ['construction', 'contract', 'healthcare'] as const
export type GraphExamplePresetID = typeof GRAPH_EXAMPLE_PRESET_IDS[number]
export interface GraphExamplePreset {
  text: string
  tags: string[]
  nodes: Node[]
  relations: Relation[]
}

function example(text: string, names: string[], links: Array<[string, string, string]>): GraphExamplePreset {
  return {
    text,
    tags: [...new Set(links.map(link => link[2]))],
    nodes: names.map(name => ({ name, attributes: [] })),
    relations: links.map(([node1, node2, type]) => ({ node1, node2, type })),
  }
}

// Fictional organizational examples, not legal terms or clinical guidance.
const presets: Record<GraphExamplePresetID, { en: GraphExamplePreset; zh: GraphExamplePreset }> = {
  construction: {
    en: example(
      'Fictional example: Example Builders constructs the Example Bridge Project for Example City Council.',
      ['Example Builders', 'Example Bridge Project', 'Example City Council'],
      [['Example Bridge Project', 'Example Builders', 'Contractor'],
        ['Example Bridge Project', 'Example City Council', 'Client']],
    ),
    zh: example(
      '虚构示例：示例施工公司承建示例桥梁项目，项目业主为示例市政单位。',
      ['示例施工公司', '示例桥梁项目', '示例市政单位'],
      [['示例桥梁项目', '示例施工公司', '承建单位'], ['示例桥梁项目', '示例市政单位', '业主单位']],
    ),
  },
  contract: {
    en: example(
      'Fictional example: Example Client and Example Supplier sign the Example Service Agreement. Example Client is the client and Example Supplier is the supplier.',
      ['Example Client', 'Example Supplier', 'Example Service Agreement'],
      [['Example Service Agreement', 'Example Client', 'Client'],
        ['Example Service Agreement', 'Example Supplier', 'Supplier']],
    ),
    zh: example(
      '虚构示例：示例甲方与示例乙方签订示例服务合同，示例甲方为委托方，示例乙方为受托方。',
      ['示例甲方', '示例乙方', '示例服务合同'],
      [['示例服务合同', '示例甲方', '委托方'], ['示例服务合同', '示例乙方', '受托方']],
    ),
  },
  healthcare: {
    en: example(
      'Fictional example: Example Hospital has Example Department. Dr Example belongs to Example Department.',
      ['Example Hospital', 'Example Department', 'Dr Example'],
      [['Example Department', 'Example Hospital', 'Hospital'], ['Dr Example', 'Example Department', 'Department']],
    ),
    zh: example(
      '虚构示例：示例医院设有示例科室，示例医生隶属于示例科室。',
      ['示例医院', '示例科室', '示例医生'],
      [['示例科室', '示例医院', '所属医院'], ['示例医生', '示例科室', '所属科室']],
    ),
  },
}

export function graphExamplePreset(id: GraphExamplePresetID, locale: string): GraphExamplePreset {
  const value = presets[id][locale.toLowerCase().startsWith('zh') ? 'zh' : 'en']
  // Editing an example must never modify the next load or another KB's data.
  return {
    text: value.text,
    tags: [...value.tags],
    nodes: value.nodes.map(node => ({ ...node, attributes: [...node.attributes] })),
    relations: value.relations.map(relation => ({ ...relation })),
  }
}
