// XSS-safe, SRE-oriented GFM Markdown renderer & follow-up extractor for AIOps Investigation Chat.

const FOLLOWUPS_RE = /<<FOLLOWUPS:\s*(\[[\s\S]*?\])\s*>>/g
const DSML_ARTIFACT_RE = /<[｜|]+(?:DSML|tool[_▁]calls)[｜|]+[\s\S]*$/g

export function normalizeCmdKey(rawCmd: string): string {
  return (rawCmd || '').trim().replace(/^\$\s+/, '').replace(/\s+/g, ' ').trim()
}

export function stripFollowUpsMarker(raw: string): { cleanText: string; followUps: string[] } {
  if (!raw) return { cleanText: '', followUps: [] }
  const followUps: string[] = []
  let text = raw.replace(FOLLOWUPS_RE, (_m, jsonArr) => {
    try {
      const parsed = JSON.parse(jsonArr)
      if (Array.isArray(parsed)) {
        for (const item of parsed) {
          const s = String(item || '').trim()
          if (s && followUps.length < 3) followUps.push(s)
        }
      }
    } catch {
      /* ignore malformed JSON */
    }
    return ''
  })

  // Hide trailing partial FOLLOWUPS or leaked internal DSML markers
  const partialIdx = text.indexOf('<<FOLLOWUPS')
  if (partialIdx !== -1) {
    text = text.slice(0, partialIdx)
  }
  text = text.replace(DSML_ARTIFACT_RE, '')
  return { cleanText: text.trim(), followUps }
}

const SAFE_READONLY_CMD_PREFIXES = [
  'df ',
  'df',
  'du ',
  'ls ',
  'stat ',
  'find /',
  'tail ',
  'head ',
  'grep ',
  'egrep ',
  'cat /',
  'wc ',
  'ps ',
  'lsof ',
  'top -b',
  'ss ',
  'netstat ',
  'ip addr',
  'ip route',
  'ip link show',
  'systemctl status ',
  'systemctl is-active ',
  'systemctl list-units',
  'systemctl --failed',
  'journalctl ',
  'dmesg',
  'nginx -t',
  'nginx -V',
  'docker ps',
  'docker images',
  'docker logs ',
  'docker inspect ',
  'docker stats --no-stream',
  'docker compose ps',
  'docker network ls',
  'docker volume ls',
  'crontab -l',
  'mount',
  'lsblk',
  'free ',
  'uptime',
  'vmstat',
  'iostat',
]

export function isSafeExecutableReadOnlyCmd(rawCmd: string): boolean {
  const cmd = (rawCmd || '').trim().replace(/^\$\s+/, '').trim()
  if (!cmd || cmd.length > 260 || cmd.includes('\n')) return false
  // Allow harmless 2>/dev/null stderr suppression while rejecting all other > or < redirections
  const withoutDevNull = cmd.replace(/(?:^|\s)2>\s*\/dev\/null(?=\s|\||$)/g, ' ').trim()
  if (/[;`><&]|\$\(|\$\{|&&|\|\|/.test(withoutDevNull)) return false
  if (/(shadow|passwd|sudoers|id_rsa|id_ed25519|\.ssh|\.env|environ|secrets?|credentials?|\.pem|\.key)/i.test(withoutDevNull)) {
    return false
  }
  // Reject follow flags
  if (/\s(-f|--follow)(\s|$)/.test(withoutDevNull) && !withoutDevNull.includes('--format')) return false
  // reject placeholders like <容器名>
  if (/<[^>]+>/.test(cmd)) return false

  return SAFE_READONLY_CMD_PREFIXES.some(prefix =>
    prefix.endsWith(' ')
      ? withoutDevNull.startsWith(prefix)
      : withoutDevNull === prefix || withoutDevNull.startsWith(prefix + ' ')
  )
}

export function extractExecutableCommandsFromMarkdown(raw: string): string[] {
  if (!raw) return []
  const found: string[] = []
  const add = (c: string) => {
    const clean = c.trim().replace(/^\$\s+/, '').trim()
    if (isSafeExecutableReadOnlyCmd(clean) && !found.includes(clean) && found.length < 4) {
      found.push(clean)
    }
  }

  const fenceRe = /```[a-zA-Z0-9_-]*\n([\s\S]*?)```/g
  let m: RegExpExecArray | null
  while ((m = fenceRe.exec(raw)) !== null) {
    for (const line of m[1].split('\n')) {
      add(line)
    }
  }

  const inlineRe = /`([^`\n]{4,180})`/g
  while ((m = inlineRe.exec(raw)) !== null) {
    add(m[1])
  }
  return found
}

export function deriveContextualFollowUps(
  content: string,
  explicitFollowUps?: string[],
  hostHint?: string,
  executedCommands?: Set<string>
): string[] {
  if (Array.isArray(explicitFollowUps) && explicitFollowUps.length > 0) {
    return explicitFollowUps
      .filter(f => {
        if (!executedCommands?.size) return true
        for (const ran of executedCommands) {
          if (ran.length >= 6 && f.includes(ran)) return false
        }
        return true
      })
      .slice(0, 3)
  }
  const cmds = extractExecutableCommandsFromMarkdown(content).filter(
    cmd => !executedCommands?.has(normalizeCmdKey(cmd))
  )
  if (!cmds.length) return []
  return cmds.slice(0, 3).map(cmd =>
    hostHint ? `在 ${hostHint} 上继续执行：${cmd}` : `继续执行只读排查：${cmd}`
  )
}

export function escapeHtml(raw: string): string {
  return (raw || '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

function encodeAttrPayload(val: string): string {
  return encodeURIComponent(val)
}

function formatInline(escapedLine: string, executedCommands?: Set<string>): string {
  let out = escapedLine

  // Inline code spans `...` (extracted into placeholders first so bold/italic/links inside code don't misfire)
  const codeSpans: string[] = []
  out = out.replace(/`([^`\n]+)`/g, (_m, innerEscaped) => {
    const rawCmd = innerEscaped
      .replace(/&amp;/g, '&')
      .replace(/&lt;/g, '<')
      .replace(/&gt;/g, '>')
      .replace(/&quot;/g, '"')
      .replace(/&#39;/g, "'")
    const idx = codeSpans.length
    const alreadyRan = executedCommands?.has(normalizeCmdKey(rawCmd))
    if (isSafeExecutableReadOnlyCmd(rawCmd) && !alreadyRan) {
      const payload = encodeAttrPayload(rawCmd.trim().replace(/^\$\s+/, ''))
      codeSpans.push(
        `<span class="md-cmd-inline-wrap"><code class="md-inline-code is-cmd">${innerEscaped}</code>` +
          `<button type="button" class="md-inline-run-btn" data-md-action="run" data-payload="${payload}" title="让 AI 继续执行此只读命令">执行</button></span>`
      )
    } else {
      codeSpans.push(`<code class="md-inline-code">${innerEscaped}</code>`)
    }
    return `@@INLINECODE_${idx}@@`
  })

  // Safe Markdown links [text](url)
  out = out.replace(/\[([^\]]+)\]\(((?:https?:\/\/|\/)[^\s)]+)\)/g, (_m, label, href) => {
    const targetAttr = href.startsWith('http') ? ' target="_blank" rel="noopener noreferrer"' : ''
    return `<a class="md-link" href="${href}"${targetAttr}>${label}</a>`
  })

  // Bold **...**
  out = out.replace(/\*\*([^*]+)\*\*/g, '<strong>$1</strong>')
  // Italic *...* (avoiding solitary asterisks)
  out = out.replace(/(^|[^*])\*([^*\s][^*]*?)\*(?!\*)/g, '$1<em>$2</em>')

  codeSpans.forEach((html, idx) => {
    out = out.replace(`@@INLINECODE_${idx}@@`, html)
  })
  return out
}

function enhanceTableCellSemantic(formattedCell: string): string {
  const plain = formattedCell.replace(/<[^>]+>/g, '').trim()
  if (!plain) return '<span class="md-cell-muted">—</span>'

  // Critical / exited / offline states
  if (/(^|\b)(Exited\s*\(\d+\)|Exited\s+\d+|CrashLoopBackOff|OOMKilled|ErrImagePull|ImagePullBackOff|offline|critical|dead)(?=$|\s|[,;)/])/i.test(plain) ||
      /^(离线|严重|异常退出|失败)$/.test(plain)) {
    return `<span class="md-status-pill is-danger">${formattedCell}</span>`
  }

  // Healthy / running / online states
  if (/\(healthy\)/i.test(plain)) {
    return formattedCell.replace(/\(healthy\)/gi, '<span class="md-status-pill is-ok">healthy</span>')
  }
  if (/^(online|healthy|running|active|正常|在线)$/i.test(plain)) {
    return `<span class="md-status-pill is-ok">${formattedCell}</span>`
  }

  // Warning / unknown states
  if (/^(unknown|warning|pending|degraded|待核查|未知|预警)$/i.test(plain) || /显示异常|未恢复/.test(plain)) {
    return `<span class="md-status-pill is-warn">${formattedCell}</span>`
  }

  // High percentage numbers (>= 85%)
  return formattedCell.replace(/\b(100(?:\.0+)?|9\d(?:\.\d+)?|8[5-9](?:\.\d+)?)%/g, '<span class="md-metric-hot">$1%</span>')
}

function splitTableCells(line: string): string[] {
  let trimmed = line.trim()
  if (trimmed.startsWith('|')) trimmed = trimmed.slice(1)
  if (trimmed.endsWith('|')) trimmed = trimmed.slice(0, -1)
  return trimmed.split('|').map(c => c.trim())
}

const TABLE_SEP_RE = /^\s*\|?\s*:?-{2,}:?\s*(\|\s*:?-{2,}:?\s*)+\|?\s*$/

function parseAlignments(sepLine: string): Array<'left' | 'center' | 'right'> {
  return splitTableCells(sepLine).map(cell => {
    const c = cell.trim()
    if (c.startsWith(':') && c.endsWith(':')) return 'center'
    if (c.endsWith(':')) return 'right'
    return 'left'
  })
}

export interface RenderMarkdownOptions {
  canWebSSH?: boolean
  executedCommands?: Set<string>
}

export function renderInvestigationMarkdown(raw: string, opts: RenderMarkdownOptions = {}): string {
  if (!raw) return ''
  const { cleanText } = stripFollowUpsMarker(raw)
  if (!cleanText) return ''

  // Normalize unclosed trailing code fence during live streaming so code blocks don't flicker as raw text
  let normalized = cleanText
  const fenceCount = (normalized.match(/```/g) || []).length
  if (fenceCount % 2 === 1) {
    normalized += '\n```'
  }

  const codeBlocks: string[] = []
  const textWithPlaceholders = normalized.replace(/```([a-zA-Z0-9_+-]*)\n([\s\S]*?)```/g, (_m, langRaw, codeBody) => {
    const idx = codeBlocks.length
    const lang = (langRaw || '').trim().toLowerCase()
    const cleanCode = codeBody.replace(/\n$/, '')
    const singleCmd = cleanCode.trim().replace(/^\$\s+/, '').trim()
    const isSafeCmd = !cleanCode.includes('\n') && isSafeExecutableReadOnlyCmd(singleCmd)
    const alreadyRan = isSafeCmd && Boolean(opts.executedCommands?.has(normalizeCmdKey(singleCmd)))
    const runnable = isSafeCmd && !alreadyRan
    const copyPayload = encodeAttrPayload(cleanCode)
    const cmdPayload = isSafeCmd ? encodeAttrPayload(singleCmd) : ''

    const langLabel = isSafeCmd
      ? alreadyRan
        ? 'Linux 只读命令（本会话已执行）'
        : 'Linux 只读诊断命令'
      : lang
        ? lang.toUpperCase()
        : '现场输出 / 代码片段'

    let actionBtns = `<button type="button" class="md-code-btn" data-md-action="copy" data-payload="${copyPayload}">复制</button>`
    if (runnable) {
      actionBtns =
        `<button type="button" class="md-code-btn is-run" data-md-action="run" data-payload="${cmdPayload}">让 AI 执行</button>` +
        (opts.canWebSSH
          ? `<button type="button" class="md-code-btn is-ssh" data-md-action="webssh" data-payload="${cmdPayload}">带入 WebSSH ↗</button>`
          : '') +
        actionBtns
    } else if (alreadyRan && opts.canWebSSH) {
      actionBtns =
        `<button type="button" class="md-code-btn is-ssh" data-md-action="webssh" data-payload="${cmdPayload}">带入 WebSSH ↗</button>` +
        actionBtns
    }

    codeBlocks.push(
      `<div class="md-code-card${runnable ? ' is-runnable' : ''}">` +
        `<div class="md-code-head"><span class="md-code-lang">${escapeHtml(langLabel)}</span>` +
        `<div class="md-code-actions">${actionBtns}</div></div>` +
        `<pre class="md-code-block"><code>${escapeHtml(cleanCode)}</code></pre>` +
      `</div>`
    )
    return `\n@@CODEBLOCK_${idx}@@\n`
  })

  const lines = textWithPlaceholders.split('\n')
  const out: string[] = []
  let i = 0

  while (i < lines.length) {
    const rawLine = lines[i]
    const trimmed = rawLine.trim()

    // 1. Empty line
    if (trimmed === '') {
      i++
      continue
    }

    // 2. Code block placeholder
    if (/^@@CODEBLOCK_\d+@@$/.test(trimmed)) {
      out.push(trimmed)
      i++
      continue
    }

    // 3. Horizontal rule
    if (/^(-{3,}|\*{3,}|_{3,})$/.test(trimmed)) {
      out.push('<hr class="md-hr" />')
      i++
      continue
    }

    // 4. GFM Table: line contains `|` and next line matches separator row
    if (rawLine.includes('|') && i + 1 < lines.length && TABLE_SEP_RE.test(lines[i + 1])) {
      const headers = splitTableCells(rawLine)
      const aligns = parseAlignments(lines[i + 1])
      i += 2
      const bodyRows: string[][] = []
      while (i < lines.length && lines[i].trim() !== '' && lines[i].includes('|') && !/^@@CODEBLOCK_\d+@@$/.test(lines[i].trim())) {
        bodyRows.push(splitTableCells(lines[i]))
        i++
      }

      const thHtml = headers
        .map((h, colIdx) => {
          const al = aligns[colIdx] || 'left'
          return `<th style="text-align:${al}">${formatInline(escapeHtml(h), opts.executedCommands)}</th>`
        })
        .join('')

      const tbHtml = bodyRows
        .map(cells => {
          const tds = headers
            .map((_h, colIdx) => {
              const al = aligns[colIdx] || 'left'
              const cellRaw = cells[colIdx] ?? ''
              const formatted = enhanceTableCellSemantic(formatInline(escapeHtml(cellRaw), opts.executedCommands))
              return `<td style="text-align:${al}">${formatted}</td>`
            })
            .join('')
          return `<tr>${tds}</tr>`
        })
        .join('')

      out.push(
        `<div class="md-table-wrap"><table class="md-table"><thead><tr>${thHtml}</tr></thead><tbody>${tbHtml}</tbody></table></div>`
      )
      continue
    }

    // 5. Headings
    const headingMatch = /^(#{1,4})\s+(.+)$/.exec(trimmed)
    if (headingMatch) {
      const level = headingMatch[1].length
      const rawTitle = headingMatch[2].trim().replace(/^【([^】]+)】$/, '$1')
      const formattedTitle = formatInline(escapeHtml(rawTitle), opts.executedCommands)
      if (level <= 2) {
        const isVerdict = /核心结论|根因结论|研判结论/.test(rawTitle)
        const isNext = /下一步建议|处置建议|排查建议/.test(rawTitle)
        const cls = isVerdict ? 'md-sec-heading is-verdict' : isNext ? 'md-sec-heading is-next' : 'md-sec-heading'
        out.push(`<h3 class="${cls}">${formattedTitle}</h3>`)
      } else if (level === 3) {
        out.push(`<h4 class="md-sub-heading">${formattedTitle}</h4>`)
      } else {
        out.push(`<h5 class="md-minor-heading">${formattedTitle}</h5>`)
      }
      i++
      continue
    }

    // 6. Blockquote
    if (trimmed.startsWith('>')) {
      const qLines: string[] = []
      while (i < lines.length && lines[i].trim().startsWith('>')) {
        qLines.push(formatInline(escapeHtml(lines[i].trim().replace(/^>\s?/, '')), opts.executedCommands))
        i++
      }
      out.push(`<blockquote class="md-quote">${qLines.join('<br />')}</blockquote>`)
      continue
    }

    // 7. Unordered list (`- ` or `* `)
    if (/^[-*]\s+/.test(trimmed)) {
      const items: string[] = []
      while (i < lines.length && /^\s*[-*]\s+/.test(lines[i])) {
        const lineText = lines[i].replace(/^\s*[-*]\s+/, '').trim()
        items.push(`<li>${formatInline(escapeHtml(lineText), opts.executedCommands)}</li>`)
        i++
      }
      out.push(`<ul class="md-list">${items.join('')}</ul>`)
      continue
    }

    // 8. Ordered list (`1. `)
    if (/^\d+\.\s+/.test(trimmed)) {
      const items: string[] = []
      while (i < lines.length) {
        const cur = lines[i]
        if (/^\s*\d+\.\s+/.test(cur)) {
          const lineText = cur.replace(/^\s*\d+\.\s+/, '').trim()
          items.push(`<li>${formatInline(escapeHtml(lineText), opts.executedCommands)}</li>`)
          i++
        } else if (/^\s{2,}[-*]\s+/.test(cur) && items.length > 0) {
          const subText = cur.replace(/^\s*[-*]\s+/, '').trim()
          items[items.length - 1] = items[items.length - 1].replace(
            /<\/li>$/,
            `<div class="md-sub-item">• ${formatInline(escapeHtml(subText), opts.executedCommands)}</div></li>`
          )
          i++
        } else {
          break
        }
      }
      out.push(`<ol class="md-list is-ordered">${items.join('')}</ol>`)
      continue
    }

    // 9. Standard paragraph (join consecutive plain lines into one clean paragraph)
    const pLines: string[] = []
    while (
      i < lines.length &&
      lines[i].trim() !== '' &&
      !/^@@CODEBLOCK_\d+@@$/.test(lines[i].trim()) &&
      !/^(#{1,4}\s+|>\s*|[-*]\s+|\d+\.\s+|-{3,}$|\*{3,}$)/.test(lines[i].trim()) &&
      !(lines[i].includes('|') && i + 1 < lines.length && TABLE_SEP_RE.test(lines[i + 1]))
    ) {
      pLines.push(formatInline(escapeHtml(lines[i].trim()), opts.executedCommands))
      i++
    }
    if (pLines.length) {
      out.push(`<p class="md-para">${pLines.join('<br />')}</p>`)
    } else {
      i++
    }
  }

  let html = out.join('')
  codeBlocks.forEach((blockHtml, idx) => {
    html = html.replace(`@@CODEBLOCK_${idx}@@`, blockHtml)
  })
  return html
}
