package kdocs

// workbookHarvestScript scans APP.workbook cells/hyperlinks for 139 share URLs.
// Simplified from 139meida harvestMobileCloudURLsFromWorkbookScript (urls only).
const workbookHarvestScript = `(() => {
  const MAX_ROWS = 2000;
  const MAX_COLS = 48;
  const MAX_URLS = 2000;
  const out = {urls: [], rowCount: 0, colCount: 0, hitCount: 0, needsRetry: false, sheetCount: 0};
  const isCandidate = (value) => {
    if (!value || value.length > 4096) return false;
    const raw = value.toString().trim();
    if (!/^https:\/\//i.test(raw)) return false;
    const lower = raw.toLowerCase();
    if (lower.includes('caiyun.139.com') || lower.includes('yun.139.com')) return true;
    if ((lower.includes('kdocs.cn') || lower.includes('wps.cn')) && lower.includes('target=')) return true;
    return false;
  };
  const unpackLink = (raw) => {
    if (raw == null) return '';
    if (typeof raw === 'string') return raw.trim();
    if (typeof raw === 'object') {
      for (const key of ['url', 'URL', 'address', 'Address', 'link', 'href', 'target', 'value', 'text']) {
        try {
          const v = raw[key];
          if (typeof v === 'string' && v.trim()) return v.trim();
        } catch (e) {}
      }
    }
    return '';
  };
  const readCell = (sheet, r, c) => {
    try {
      if (typeof sheet.getCellStringSure === 'function') {
        const v = sheet.getCellStringSure(r, c);
        if (v != null && String(v).trim()) return String(v).trim();
      }
    } catch (e) {}
    try {
      if (typeof sheet.getCellString === 'function') {
        const v = sheet.getCellString(r, c);
        if (v != null && String(v).trim()) return String(v).trim();
      }
    } catch (e) {}
    return '';
  };
  const readHyperlink = (sheet, r, c) => {
    for (const name of ['getHyperlink', 'queryHyperlink']) {
      try {
        if (typeof sheet[name] !== 'function') continue;
        const packed = unpackLink(sheet[name](r, c));
        if (packed) return packed;
      } catch (e) {}
    }
    return '';
  };
  const num = (v, fallback) => {
    const n = Number(v);
    return Number.isFinite(n) ? n : fallback;
  };
  const parseUsedRange = (sheet) => {
    let range = null;
    for (const name of ['getUsedRANGE', 'getUsedRange', 'getUsedrange']) {
      try {
        if (typeof sheet[name] === 'function') {
          range = sheet[name]();
          if (range) break;
        }
      } catch (e) {}
    }
    try { if (!range && sheet.usedRange) range = sheet.usedRange; } catch (e) {}
    let minR = 0, maxR = -1, minC = 0, maxC = -1;
    if (range == null) {
      return {minR: 0, maxR: Math.min(MAX_ROWS, 400) - 1, minC: 0, maxC: Math.min(MAX_COLS, 20) - 1};
    }
    if (Array.isArray(range) && range.length >= 4) {
      minR = num(range[0], 0); minC = num(range[1], 0);
      maxR = num(range[2], minR); maxC = num(range[3], minC);
      return {minR, maxR, minC, maxC};
    }
    if (typeof range === 'object') {
      const pick = (obj, keys, fb) => {
        for (const k of keys) {
          try {
            if (typeof obj[k] === 'function') {
              const v = num(obj[k](), NaN);
              if (Number.isFinite(v)) return v;
            } else if (obj[k] != null) {
              const v = num(obj[k], NaN);
              if (Number.isFinite(v)) return v;
            }
          } catch (e) {}
        }
        return fb;
      };
      minR = pick(range, ['rowFrom', 'startRow', 'RowFrom', 'minRow', 'row', 'r1', 'beginRow'], 0);
      minC = pick(range, ['colFrom', 'startCol', 'ColFrom', 'minCol', 'col', 'c1', 'beginCol'], 0);
      maxR = pick(range, ['rowTo', 'endRow', 'RowTo', 'maxRow', 'r2', 'lastRow'], NaN);
      maxC = pick(range, ['colTo', 'endCol', 'ColTo', 'maxCol', 'c2', 'lastCol'], NaN);
      const rc = pick(range, ['rowCount', 'RowCount', 'rows'], NaN);
      const cc = pick(range, ['colCount', 'ColCount', 'cols'], NaN);
      if (!Number.isFinite(maxR) && Number.isFinite(rc) && rc > 0) maxR = minR + rc - 1;
      if (!Number.isFinite(maxC) && Number.isFinite(cc) && cc > 0) maxC = minC + cc - 1;
      if (!Number.isFinite(maxR)) maxR = minR;
      if (!Number.isFinite(maxC)) maxC = minC;
      return {minR, maxR, minC, maxC};
    }
    return {minR: 0, maxR: Math.min(MAX_ROWS, 400) - 1, minC: 0, maxC: Math.min(MAX_COLS, 20) - 1};
  };
  const pushSheet = (sheets, seen, sheet) => {
    if (!sheet || seen.has(sheet)) return;
    seen.add(sheet);
    sheets.push(sheet);
  };
  const collectSheets = (wb) => {
    const sheets = [];
    const seen = new Set();
    const absorbList = (list) => {
      if (!list) return;
      try {
        if (Array.isArray(list)) {
          for (let i = 0; i < list.length; i++) pushSheet(sheets, seen, list[i]);
          return;
        }
      } catch (e) {}
      try {
        if (typeof list.length === 'number' && list.length >= 0) {
          const n = Math.min(list.length, 64);
          for (let i = 0; i < n; i++) {
            let item = null;
            try { if (typeof list.item === 'function') item = list.item(i); } catch (e) {}
            try { if (item == null && typeof list.getItem === 'function') item = list.getItem(i); } catch (e) {}
            try { if (item == null && typeof list.get === 'function') item = list.get(i); } catch (e) {}
            try { if (item == null) item = list[i]; } catch (e) {}
            pushSheet(sheets, seen, item);
          }
        }
      } catch (e) {}
    };
    try { if (typeof wb.getWorksheets === 'function') absorbList(wb.getWorksheets()); } catch (e) {}
    try { if (typeof wb.getSheets === 'function') absorbList(wb.getSheets()); } catch (e) {}
    try { absorbList(wb._sheets); } catch (e) {}
    try { absorbList(wb.sheets); } catch (e) {}
    try { absorbList(wb._worksheets); } catch (e) {}
    try {
      const n = (typeof wb.getSheetCount === 'function') ? Number(wb.getSheetCount())
        : (typeof wb.sheetCount === 'number') ? wb.sheetCount : NaN;
      if (Number.isFinite(n) && n > 0) {
        const lim = Math.min(n, 64);
        for (let i = 0; i < lim; i++) {
          try { if (typeof wb.getSheet === 'function') pushSheet(sheets, seen, wb.getSheet(i)); } catch (e) {}
          try { if (typeof wb.getWorksheet === 'function') pushSheet(sheets, seen, wb.getWorksheet(i)); } catch (e) {}
        }
      }
    } catch (e) {}
    try { if (typeof wb.getActiveSheet === 'function') pushSheet(sheets, seen, wb.getActiveSheet()); } catch (e) {}
    return sheets;
  };
  const scanSheet = (sheet, seen, urls) => {
    if (!sheet || urls.length >= MAX_URLS) return {rows: 0, cols: 0};
    const used = parseUsedRange(sheet);
    let minR = Math.max(0, Math.floor(used.minR));
    let minC = Math.max(0, Math.floor(used.minC));
    let maxR = Math.floor(used.maxR);
    let maxC = Math.floor(used.maxC);
    if (maxR < minR) maxR = minR;
    if (maxC < minC) maxC = minC;
    if (maxR - minR + 1 > MAX_ROWS) maxR = minR + MAX_ROWS - 1;
    if (maxC - minC + 1 > MAX_COLS) maxC = minC + MAX_COLS - 1;
    const rows = maxR - minR + 1;
    const cols = maxC - minC + 1;
    for (let r = minR; r <= maxR; r++) {
      if (urls.length >= MAX_URLS) break;
      for (let c = minC; c <= maxC; c++) {
        if (urls.length >= MAX_URLS) break;
        const candidates = [];
        const cellText = readCell(sheet, r, c);
        if (cellText) candidates.push(cellText);
        const link = readHyperlink(sheet, r, c);
        if (link) candidates.push(link);
        for (const cand of candidates) {
          const raw = (cand || '').toString().trim();
          if (!isCandidate(raw)) continue;
          const key = raw.toLowerCase();
          if (seen.has(key)) continue;
          seen.add(key);
          out.hitCount += 1;
          urls.push(raw);
          break;
        }
      }
    }
    return {rows, cols};
  };
  try {
    const app = globalThis.APP;
    if (!app) { out.needsRetry = true; return out; }
    if (!app.workbook) return out;
    const wb = app.workbook;
    const canList = typeof wb.getWorksheets === 'function' ||
      typeof wb.getSheets === 'function' ||
      typeof wb.getActiveSheet === 'function' ||
      typeof wb.getSheet === 'function' ||
      typeof wb.getWorksheet === 'function' ||
      wb._sheets != null || wb.sheets != null || wb._worksheets != null;
    if (!canList) { out.needsRetry = true; return out; }
    const sheets = collectSheets(wb);
    out.sheetCount = sheets.length;
    if (sheets.length === 0) { out.needsRetry = true; return out; }
    const seen = new Set();
    const urls = [];
    let totalRows = 0, maxCols = 0;
    for (let si = 0; si < sheets.length; si++) {
      if (urls.length >= MAX_URLS) break;
      const stats = scanSheet(sheets[si], seen, urls);
      totalRows += stats.rows;
      if (stats.cols > maxCols) maxCols = stats.cols;
    }
    out.rowCount = totalRows;
    out.colCount = maxCols;
    out.urls = urls;
    return out;
  } catch (e) {
    out.needsRetry = true;
    return out;
  }
})()`
