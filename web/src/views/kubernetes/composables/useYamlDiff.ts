export type DiffType = 'same' | 'add' | 'delete' | 'change'

export interface DiffRow {
  type: DiffType
  leftNumber?: number
  rightNumber?: number
  leftText?: string
  rightText?: string
}

export function useYamlDiff() {
  const buildSideBySideDiff = (original: string, modified: string): DiffRow[] => {
    if (original === modified) return []

    const left = original.split('\n')
    const right = modified.split('\n')
    const lcs = buildLcsTable(left, right)
    const ops: Array<{ type: 'same' | 'delete' | 'add'; text: string; leftNumber?: number; rightNumber?: number }> = []
    let i = 0
    let j = 0

    while (i < left.length && j < right.length) {
      if (left[i] === right[j]) {
        ops.push({ type: 'same', text: left[i], leftNumber: i + 1, rightNumber: j + 1 })
        i++
        j++
      } else if (lcs[i + 1][j] >= lcs[i][j + 1]) {
        ops.push({ type: 'delete', text: left[i], leftNumber: i + 1 })
        i++
      } else {
        ops.push({ type: 'add', text: right[j], rightNumber: j + 1 })
        j++
      }
    }
    while (i < left.length) {
      ops.push({ type: 'delete', text: left[i], leftNumber: i + 1 })
      i++
    }
    while (j < right.length) {
      ops.push({ type: 'add', text: right[j], rightNumber: j + 1 })
      j++
    }

    return compactDiffOps(ops)
  }

  return {
    buildSideBySideDiff
  }
}

function buildLcsTable(left: string[], right: string[]): number[][] {
  const table = Array.from({ length: left.length + 1 }, () => Array(right.length + 1).fill(0))
  for (let i = left.length - 1; i >= 0; i--) {
    for (let j = right.length - 1; j >= 0; j--) {
      table[i][j] = left[i] === right[j] ? table[i + 1][j + 1] + 1 : Math.max(table[i + 1][j], table[i][j + 1])
    }
  }
  return table
}

function compactDiffOps(ops: Array<{ type: 'same' | 'delete' | 'add'; text: string; leftNumber?: number; rightNumber?: number }>): DiffRow[] {
  const rows: DiffRow[] = []
  let index = 0

  while (index < ops.length) {
    const current = ops[index]
    if (current.type === 'same') {
      rows.push({
        type: 'same',
        leftNumber: current.leftNumber,
        rightNumber: current.rightNumber,
        leftText: current.text,
        rightText: current.text
      })
      index++
      continue
    }

    const deleted: typeof ops = []
    const added: typeof ops = []
    while (ops[index]?.type === 'delete') {
      deleted.push(ops[index])
      index++
    }
    while (ops[index]?.type === 'add') {
      added.push(ops[index])
      index++
    }

    const max = Math.max(deleted.length, added.length)
    for (let offset = 0; offset < max; offset++) {
      const left = deleted[offset]
      const right = added[offset]
      rows.push({
        type: left && right ? 'change' : left ? 'delete' : 'add',
        leftNumber: left?.leftNumber,
        rightNumber: right?.rightNumber,
        leftText: left?.text,
        rightText: right?.text
      })
    }
  }

  return rows
}
