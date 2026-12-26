import assert from 'node:assert/strict'
import test from 'node:test'
import Papa from 'papaparse'
import { CsvError, encodeFAQCsv, parseFAQCsv, readFAQExport } from './faqCsv'

const header = '分类,问题,weknora_faq_v2_similar_questions_json(相似问题),weknora_faq_v2_negative_questions_json(反例问题),weknora_faq_v2_answers_json(机器人回答),是否全部回复,是否停用,是否禁止被推荐'
const source = [
  ['请按步骤操作\n## 开票\n进入订单页'], ['## 开票\n进入订单页'], ['货号##规格'], ['货号', '规格'],
  ['点击"开票",确认\n下一行'], ['a##b', 'c'], ['甲#', '乙'], ['甲##乙', '丙'], ['开头', 'A\r\nB', 'A\\nB'],
].map((answers, index) => ({
  standard_question: '问题##' + index, tag_name: '标签##', answers, similar_questions: ['甲##问', '乙问'],
  negative_questions: ['反##例'], answer_strategy: index % 2 ? 'random' as const : 'all' as const,
  is_enabled: true, is_recommended: false,
}))

test('v2 reads an independent UTF-8 sample and keeps array boundaries without a BOM', () => {
  const sample = [
    header, '财务,如何开票？,[],[],"[""请按步骤操作\\n## 开票\\n进入订单页""]",TRUE,FALSE,FALSE',
    '商品,货号说明？,[],[],"[""货号##规格""]",FALSE,FALSE,TRUE',
    '商品,两条信息？,[],[],"[""货号"",""规格""]",,,',
  ].join('\n')
  const { format, entries, risks } = parseFAQCsv(sample)
  assert.equal(format, 'v2')
  assert.deepEqual(risks, [])
  assert.deepEqual(entries.map(e => e.answers), [source[0].answers, ['货号##规格'], ['货号', '规格']])
  assert.deepEqual(entries.map(e => e.answer_strategy), ['all', 'random', undefined])
  assert.deepEqual(entries.map(e => e.is_recommended), [true, false, undefined])
  assert.deepEqual(entries.map(e => e.is_enabled), [true, true, undefined])
})

test('the actual JSON export has a typed schema and produces an eight-column CSV with a BOM', () => {
  const text = encodeFAQCsv(readFAQExport(JSON.stringify(source)))
  assert.equal(text.charCodeAt(0), 0xfeff)
  assert.equal(text.slice(1).split(/\r?\n/)[0], header)
  const rows = Papa.parse<string[]>(text).data
  assert.deepEqual(rows.slice(1).map(row => JSON.parse(row[4])), source.map(e => e.answers))
  assert.deepEqual(rows[1].slice(5), ['TRUE', 'FALSE', 'TRUE'])
  const parsed = parseFAQCsv(text)
  assert.deepEqual(JSON.parse(JSON.stringify(parsed.entries)), source)
  assert.equal(parsed.risks.length, 0)
  const minimal = { id: 0, standard_question: 'Q', answers: ['A'], is_enabled: false, is_recommended: true }
  const single = encodeFAQCsv(readFAQExport(JSON.stringify([minimal])))
  assert.deepEqual(Papa.parse<string[]>(single).data[1], ['', 'Q', '[]', '[]', '["A"]', '', 'TRUE', 'FALSE'])
  assert.deepEqual(parseFAQCsv(encodeFAQCsv([])).entries, [])
  for (const invalid of [null, {}, [null], [{ ...minimal, answers: [' '] }], [{ ...minimal, similar_questions: 'a' }],
    [{ ...minimal, answer_strategy: 'none' }], [{ ...minimal, is_enabled: 1 }], [{ ...minimal, tag_name: 1 }]]) {
    assert.throws(() => readFAQExport(JSON.stringify(invalid)))
  }
})

test('the three versioned keys are mandatory, unique and incompatible with legacy aliases', () => {
  for (const invalid of [
    header.replace('v2', 'v3'), header.replace('weknora_faq_v2_answers_json', 'answers'),
    header.replace('weknora_faq_v2_answers_json', 'weknora_faq_v2_negative_questions_json'),
    header.replace(/weknora_faq_v2_/g, ''), header + ',机器人回答', header + ',similar_questions',
    header.replace(/,weknora_faq_v2_answers_json\(机器人回答\)/, ''),
  ]) assert.throws(() => parseFAQCsv(invalid), CsvError)
})

test('bad v2 cells fail the whole file with a logical record and field, without raw values in errors', () => {
  const good = ['', '上\n行', '[]', '[]', '["A"]', '', '', '']
  for (const value of ['', 'not-json', 'null', '"abc"', '{}', '["a",null]', '[1]', '[["b"]]']) {
    const text = header + '\n' + Papa.unparse([good, ['', '问题二', '[]', value, '["B"]', '', '', ''], good], { newline: '\n' })
    assert.throws(() => parseFAQCsv(text), (err: unknown) => {
      assert.ok(err instanceof CsvError)
      assert.equal(err.record, 2)
      assert.equal(err.question, '问题二')
      assert.equal(err.column, 'weknora_faq_v2_negative_questions_json')
      assert.doesNotMatch(err.message, /not-json|问题二/)
      return true
    })
  }
  assert.throws(() => parseFAQCsv(header + '\n,Q,[],[]'), CsvError)
})

test('legacy aliases and a failed-entry report keep original multi-line cells and expose loss', () => {
  const { format, entries, risks } = parseFAQCsv(Papa.unparse([
    ['错误原因', '分类(必填)', '问题', '机器人回答(必填-多个用##分隔)', '相似问题', '反例问题'],
    ['bad##reason', 'tag##1', 'Q##1', '请操作\n## 开票', '甲####乙', '##'],
    ['', '', 'Q2', '["甲","乙"]', '', ''],
    ['', '', 'Q3', '完整\r\n一条', '', ''],
  ]))
  assert.equal(format, 'legacy')
  assert.equal(risks.length, 3)
  assert.deepEqual(risks.map(r => [r.index, r.raw, r.split]), [
    [0, '请操作\n## 开票', ['请操作', '开票']], [0, '甲####乙', ['甲', '乙']], [0, '##', []],
  ])
  assert.deepEqual(entries[1].answers, ['["甲","乙"]'])
  assert.deepEqual(entries[2].answers, ['完整\r\n一条'])
  assert.equal(entries[0].is_recommended, undefined)
  const english = parseFAQCsv('QUESTION\tANSWERS\tSimilar_questions\tNegative_questions\ttag_name\ttag_id\nQ\t## 开票\t甲##乙\t丙##丁\tA\t21')
  assert.equal(english.entries[0].tag_id, 21)
  assert.deepEqual(english.risks.map(r => r.split), [['开票'], ['甲', '乙'], ['丙', '丁']])
})

test('duplicate legacy columns cannot overwrite the cell that needs review', () => {
  for (const columns of [
    ['机器人回答', '机器人回答'], ['机器人回答(必填)', ' 机器人回答 (草稿) '],
    ['ANSWERS (required)', ' answers '], ['机器人回答', 'Answers'],
    ['问题', 'question'], ['Question', 'standard_question'], ['标签', '分类'], ['分类', 'tag_name'],
    ['相似问题', 'similar_questions'], ['negative_questions', '反例问题'],
    ['是否全部回复', '是否全部回复(选填)'], ['是否停用', '是否停用'], ['是否禁止被推荐', '是否禁止被推荐'],
    ['tag_id', 'TAG_ID'],
  ]) {
    assert.throws(() => parseFAQCsv(Papa.unparse([columns, ['首次##备用', '草稿']])), (err: unknown) => {
      assert.ok(err instanceof CsvError)
      assert.ok(err.conflict)
      return true
    })
  }
  const valid = parseFAQCsv('tag_id,tag_name,QUESTION,Answers\n21,财务,Q,首次##备用')
  assert.equal(valid.entries[0].tag_id, 21)
  assert.equal(valid.entries[0].tag_name, '财务')
  assert.deepEqual(valid.risks[0].split, ['首次', '备用'])
})

test('quote diagnostics count nonempty CSV records, preserving newlines inside quoted fields', () => {
  for (const line of ['\r\n', '\n']) {
    for (const prefix of ['', '\ufeff' + line + line, ',,,,,,,' + line]) {
      const text = prefix + [
        header, '财务##开票,首问,[],[],"[""A""]",TRUE,FALSE,FALSE', '',
        '财务,出错的第二条,[],[],"未闭合',
      ].join(line)
      for (const variant of [text, text.replace('首问', '"首' + line + '问"'), text.replace('财务,出错', ', , , , , , ,' + line + '财务,出错')]) {
        assert.throws(() => parseFAQCsv(variant), (err: unknown) => {
          assert.ok(err instanceof CsvError)
          assert.equal(err.record, 2)
          assert.equal(err.question, '出错的第二条')
          assert.equal(err.column, 'weknora_faq_v2_answers_json')
          return true
        })
      }
    }
  }
})
