const audit = JSON.parse(document.querySelector('#audit').textContent);
const rules = Array.from(document.querySelectorAll('.rule'));
const query = document.querySelector('#query'), statusFilter = document.querySelector('#status');
const families = new Map();
for (const row of rules) {
 const counts=families.get(row.dataset.family) || [0,0,0];
 counts[row.dataset.status==='Clean'?0:row.dataset.status==='Findings'?1:2]++;
 families.set(row.dataset.family,counts);
}
for (const [name,counts] of families) {
 const tr=document.createElement('tr'), cell=tr.insertCell(), button=document.createElement('button');
 button.textContent=name;
 button.onclick=()=>{query.value=name;statusFilter.value='All';filterRules();location.hash='trusses';query.focus()};
 cell.append(button);
 for (const count of counts) tr.insertCell().textContent=count;
 document.querySelector('#familyRows').append(tr);
}
function filterRules(){
 const term=query.value.trim().toLowerCase();
 for(const row of rules) row.hidden=!row.querySelector('summary').textContent.toLowerCase().includes(term)||(statusFilter.value!=='All' && row.dataset.status!==statusFilter.value);
 document.querySelector('#matches').textContent=rules.filter(row=>!row.hidden).length+' of '+rules.length+' trusses';
}
query.addEventListener('input',filterRules);statusFilter.addEventListener('change',filterRules);filterRules();
function followAnchor(){
 const row=document.getElementById(decodeURIComponent(location.hash.slice(1)));
 if(row?.matches('tr[data-file]')){row.closest('details').open=true;row.scrollIntoView();return}
 if(row instanceof HTMLDetailsElement){if(row.hidden){query.value='';statusFilter.value='All';filterRules()}row.open=true;row.scrollIntoView()}
}
window.addEventListener('hashchange',followAnchor);followAnchor();
const manual=new DOMParser().parseFromString(JSON.parse(document.getElementById("manual-data").textContent),'text/html');
for(const row of rules){
 const section=manual.getElementById(row.id);
 if(section){const example=row.querySelector('.example'); example.hidden=false;
 example.addEventListener('toggle',()=>{if(example.open && !example.lastElementChild.hasChildNodes())example.lastElementChild.append(...Array.from(section.children).slice(1).map(child=>child.cloneNode(true)))},{once:true})}
}
document.querySelector('#save').onclick=()=>{
 const link=document.createElement('a');link.href=URL.createObjectURL(new Blob([JSON.stringify(audit,null,2)],{type:'application/json'}));
 link.download='audit.json';link.click();setTimeout(()=>URL.revokeObjectURL(link.href),1000);
};
document.querySelector('#compare').onchange=async function(){
 const message=document.querySelector('#comparison'), list=document.querySelector('#changes');list.replaceChildren();
 if(!this.files.length){message.textContent='';return}
 try{
 const prior=JSON.parse(await this.files[0].text());
 let old;
 if(prior.schema===audit.schema && prior.kind==='audit' && prior.scope?.whole) {
   old=new Map(prior.outcomes.filter(o=>o.status!=='not_run').map(o=>[o.truss_code,(o.existing_count||0)+(o.new_count||0)]));
 } else if(prior.schema==='policy-profile/v1') {
   old=new Map(prior.policies.filter(p=>p.status==='counted').map(p=>[p.id,p.total]));
 } else {throw Error('Choose a whole-module audit or a policy profile JSON file.')}
 if((prior.registry_digest||prior.registry)!==audit.registry_digest)throw Error('These runs use different registry definitions.');
 let comparable=0;
 for(const item of audit.outcomes){
 const before=old.get(item.truss_code);
 if(before===undefined||item.status==='not_run')continue;
 comparable++;const delta=(item.existing_count||0)+(item.new_count||0)-before;
 if(delta){const li=document.createElement('li');li.textContent=item.truss_code+' · '+(delta>0?'+':'')+delta;list.append(li)}
 }
 message.textContent=comparable+' comparable checks · '+list.children.length+' changed counts';
 }catch(error){message.textContent=error.message}
};

function svgNode(parent, tag, attributes, label) {
  const node = document.createElementNS('http://www.w3.org/2000/svg', tag);
  for (const [key, value] of Object.entries(attributes || {})) node.setAttribute(key, value);
  if (label !== undefined) node.textContent = label;
  parent.append(node);
  return node;
}

function drawFamilies() {
  const svg = document.querySelector('#family-radar');
  const measured = [...families].filter(([, [clean, findings]]) => clean + findings > 0);
  if (measured.length < 3) {
    svg.replaceWith('A radar needs at least three measured families. See the counts in the table.');
    return;
  }
  const points = [];
  for (const radius of [25, 50, 75, 100]) svgNode(svg, 'circle', {cx: 0, cy: 0, r: radius});
  for (const [i, [family, [clean, findings]]] of measured.entries()) {
    const angle = i * 2 * Math.PI / measured.length - Math.PI / 2;
    const x = Math.cos(angle), y = Math.sin(angle);
    const share = clean / (clean + findings);
    points.push([100 * share * x, 100 * share * y].join(','));
    const axis = svgNode(svg, 'line', {x1: 0, y1: 0, x2: 100*x, y2: 100*y});
    const link = svgNode(svg, 'a', {href: '#trusses'});
    svgNode(link, 'title', {}, family + ': ' + clean + ' of ' + (clean + findings) + ' clean');
    svgNode(link, 'text', {x: 108*x, y: 108*y, 'text-anchor': Math.abs(x)<.1 ? 'middle' : x>0 ? 'start' : 'end'}, family);
    link.addEventListener('pointerenter', () => { axis.classList.add('active'); link.classList.add('active'); });
    link.addEventListener('pointerleave', () => { axis.classList.remove('active'); link.classList.remove('active'); });
    link.addEventListener('click', () => {
      query.value = family;
      statusFilter.value = 'All';
      filterRules();
    });
  }
  svgNode(svg, 'polygon', {points: points.join(' '), 'pointer-events':'none'});
}
drawFamilies();

const mapData = JSON.parse(document.querySelector('#map-data').textContent);
const coverage = JSON.parse(document.querySelector('#package-coverage').textContent) || {};

const occurrences = new Map();
for (const item of document.querySelectorAll('.rule[data-status="Findings"] li[data-source]')) {
  const path = item.dataset.source;
  occurrences.set(path, (occurrences.get(path) || 0) + 1);
}

function dirOf(dir) {
  return dir === '.' ? '.' : dir.split('/')[0];
}

// Package summaries join the import graph with the file measurements the
// heatmap uses. Occurrence counts roll up from the reported findings.
const packages = mapData.packages.map(pkg => {
  const files = (pkg.files || []).map(file => {
    const path = pkg.dir === '.' ? file.name : pkg.dir + '/' + file.name;
    return {name: file.name, path, lines: file.lines, count: occurrences.get(path) || 0};
  });
  return {
    dir: pkg.dir,
    imports: pkg.imports || [],
    files,
    lines: files.reduce((n, file) => n + file.lines, 0),
    count: files.reduce((n, file) => n + file.count, 0),
    coverage: coverage[pkg.dir],
  };
});

// Directory summaries are one level above packages: the first path segment.
// Coverage is a line-weighted average; a directory is unmeasured only when
// nothing in it is measured.
const directories = [];
{
  const byDir = new Map();
  for (const pkg of packages) {
    const dir = dirOf(pkg.dir);
    if (!byDir.has(dir)) byDir.set(dir, {dir, lines: 0, count: 0, weighted: 0, covered: 0, imports: new Set()});
    const entry = byDir.get(dir);
    entry.lines += pkg.lines;
    entry.count += pkg.count;
    if (pkg.coverage !== undefined) { entry.weighted += pkg.lines * pkg.coverage; entry.covered += pkg.lines; }
    for (const imp of pkg.imports) {
      const target = dirOf(imp);
      if (target !== dir) entry.imports.add(target);
    }
  }
  for (const entry of byDir.values()) {
    directories.push({
      dir: entry.dir,
      lines: entry.lines,
      count: entry.count,
      coverage: entry.covered > 0 ? Math.round(entry.weighted / entry.covered) : undefined,
      imports: [...entry.imports].sort(),
    });
  }
  directories.sort((a, b) => a.dir.localeCompare(b.dir));
}

let heatScope = '';

function heatTiles() {
  const zoom = document.querySelector('#heat-zoom').value;
  if (zoom === 'directory') {
    return directories.filter(dir => dir.lines > 0).map(dir => ({
      label: dir.dir, name: dir.dir, lines: dir.lines, count: dir.count, coverage: dir.coverage,
      expandZoom: 'package', expandScope: dir.dir,
    })).sort((a, b) => a.label.localeCompare(b.label));
  }
  if (zoom === 'package') {
    const list = heatScope ? packages.filter(pkg => dirOf(pkg.dir) === heatScope) : packages;
    return list.filter(pkg => pkg.lines > 0).map(pkg => ({
      label: pkg.dir, name: pkg.dir, lines: pkg.lines, count: pkg.count, coverage: pkg.coverage,
      expandZoom: 'file', expandScope: pkg.dir,
    })).sort((a, b) => a.label.localeCompare(b.label));
  }
  let list;
  if (!heatScope) {
    list = packages;
  } else {
    const direct = packages.filter(pkg => pkg.dir === heatScope);
    list = direct.length ? direct : packages.filter(pkg => dirOf(pkg.dir) === heatScope);
  }
  return list.flatMap(pkg => pkg.files.map(file => ({
    label: file.path, name: file.name, lines: file.lines, count: file.count, coverage: pkg.coverage,
    href: '#' + encodeURIComponent('file-' + pkg.dir + '/' + file.name),
  }))).filter(file => file.lines > 0).sort((a, b) => a.label.localeCompare(b.label));
}

function applyHeatNav(zoom, scope) {
  heatScope = scope;
  document.querySelector('#heat-zoom').value = zoom;
  drawHeatmap();
}

function breadcrumbItems() {
  const items = [];
  const zoom = document.querySelector('#heat-zoom').value;
  if (!heatScope) return items;
  if (zoom === 'package') {
    items.push({label: heatScope, zoom: 'package', scope: heatScope});
    return items;
  }
  const parts = heatScope.split('/');
  let prefix = '';
  for (let i = 0; i < parts.length; i++) {
    prefix = prefix ? prefix + '/' + parts[i] : parts[i];
    items.push({label: prefix, zoom: i === parts.length - 1 ? 'file' : 'package', scope: prefix});
  }
  return items;
}

function drawBreadcrumb() {
  const nav = document.querySelector('#heat-breadcrumb');
  if (!nav) return;
  nav.replaceChildren();
  const items = breadcrumbItems();
  nav.hidden = items.length === 0;
  if (items.length === 0) return;
  const all = document.createElement('a');
  all.href = '#heatmap';
  all.textContent = 'All';
  all.addEventListener('click', event => { event.preventDefault(); applyHeatNav('package', ''); });
  nav.append(all);
  for (const item of items) {
    const sep = document.createElement('span');
    sep.className = 'crumb-sep';
    sep.textContent = '›';
    nav.append(sep);
    if (item === items[items.length - 1]) {
      const current = document.createElement('span');
      current.className = 'crumb-current';
      current.textContent = item.label;
      nav.append(current);
    } else {
      const link = document.createElement('a');
      link.href = '#heatmap';
      link.textContent = item.label;
      link.addEventListener('click', event => { event.preventDefault(); applyHeatNav(item.zoom, item.scope); });
      nav.append(link);
    }
  }
}

function drawLegend(byCoverage) {
  const legend = document.querySelector('#heat-legend');
  if (!legend) return;
  legend.replaceChildren();
  legend.append('Less ');
  const bar = document.createElement('span');
  bar.className = 'heat-legend-bar';
  legend.append(bar, ' More');
  if (byCoverage) {
    const gray = document.createElement('span');
    gray.className = 'heat-legend-gray';
    legend.append(' · ', gray, ' unmeasured');
  }
}

function drawHeatmap() {
  const svg = document.querySelector('#file-tiles');
  const byCoverage = document.querySelector('#heat-lens').value === 'coverage';
  const zoom = document.querySelector('#heat-zoom').value;
  const zoomLabel = zoom === 'package' ? 'packages' : zoom === 'directory' ? 'directories' : 'files';
  const hint = zoom === 'directory' ? 'Click a directory to see its packages.'
    : zoom === 'package' ? 'Click a package to see its files.'
    : 'Select a file to open it in the package tables.';
  const key = document.querySelector('#heat-key');
  const info = document.querySelector('#tile-info');
  const items = heatTiles();
  drawBreadcrumb();
  svg.replaceChildren();
  info.textContent = '';
  key.textContent = (byCoverage
    ? 'Area shows ' + zoomLabel + ' by lines. Darker blue means higher package coverage. Gray means unmeasured. '
    : 'Area shows ' + zoomLabel + ' by lines. Darker blue means more reported occurrences per line. ') + hint;
  if (byCoverage && document.querySelector('#coverage-note')) {
    key.textContent += ' ' + document.querySelector('#coverage-note').content.textContent;
  }
  if (!items.length) {
    key.textContent = 'No active build file measurements are available for this run.';
    const legend = document.querySelector('#heat-legend');
    if (legend) legend.replaceChildren();
    return;
  }
  drawLegend(byCoverage);
  const peak = items.reduce((value, item) => Math.max(value, item.count / item.lines), 0);
  function tile(item, x, y, width, height) {
    const fraction = byCoverage ? (item.coverage === undefined ? NaN : item.coverage / 100) : peak ? item.count / item.lines / peak : 0;
    const shade = Number.isFinite(fraction)
      ? 'color-mix(in srgb, var(--accent) ' + (12 + 80*fraction) + '%, var(--panel))' : 'var(--line)';
    const detail = item.label + ' · ' + item.lines + ' lines · ' + (byCoverage
      ? (item.coverage === undefined ? 'coverage unmeasured' : item.coverage + '% package coverage')
      : item.count + ' reported occurrences');
    let link;
    if (item.href) {
      link = svgNode(svg, 'a', {href: item.href, 'aria-label': detail});
      svgNode(link, 'title', {}, detail);
    } else {
      link = svgNode(svg, 'a', {href: '#heatmap', 'role': 'button', 'aria-label': 'Expand ' + detail});
      svgNode(link, 'title', {}, detail + ' · click to expand');
      link.addEventListener('click', event => { event.preventDefault(); applyHeatNav(item.expandZoom, item.expandScope); });
    }
    svgNode(link, 'rect', {x, y, width, height, fill: shade});
    if (width > 8 * item.name.length && height > 15) {
      svgNode(link, 'text', {x: x+4, y: y+12}, item.name);
    }
    for (const event of ['focus', 'pointerenter']) link.addEventListener(event, () => { info.textContent = detail; });
  }
  function partition(start, end, total, x, y, width, height) {
    if (end-start === 1) return tile(items[start], x, y, width, height);
    let split = start+1, left = items[start].lines;
    while (split < end-1 && Math.abs(left + items[split].lines - total/2) < Math.abs(left - total/2)) {
      left += items[split++].lines;
    }
    const ratio = left/total;
    if (width >= height) {
      partition(start, split, left, x, y, width*ratio, height);
      partition(split, end, total-left, x+width*ratio, y, width*(1-ratio), height);
    } else {
      partition(start, split, left, x, y, width, height*ratio);
      partition(split, end, total-left, x, y+height*ratio, width, height*(1-ratio));
    }
  }
  partition(0, items.length, items.reduce((n, item) => n + item.lines, 0), 0, 0, 800, 320);
}

function graphNodes() {
  if (document.querySelector('#graph-zoom').value === 'directory') {
    return directories.map(dir => ({id: dir.dir, label: dir.dir, imports: dir.imports}));
  }
  return packages.map(pkg => ({id: pkg.dir, label: pkg.dir, imports: pkg.imports}));
}

function drawGraph() {
  const svg = document.querySelector('#import-network');
  if (!svg) return;
  const zoom = document.querySelector('#graph-zoom').value;
  const labelMode = document.querySelector('#graph-labels').value;
  const nodes = graphNodes();
  svg.replaceChildren();
  if (!nodes.length) {
    svg.replaceWith('No Go packages found.');
    return;
  }
  const radius = nodes.length === 1 ? 0 : 108;
  const byId = new Map(nodes.map(node => [node.id, node]));
  const importers = new Map(nodes.map(node => [node.id, 0]));
  for (const node of nodes) for (const imp of node.imports) importers.set(imp, (importers.get(imp) || 0) + 1);
  nodes.forEach((node, i) => {
    const angle = 2 * Math.PI * i / nodes.length;
    node.x = Math.round(radius * Math.sin(angle));
    node.y = -Math.round(radius * Math.cos(angle));
  });
  const showLabels = labelMode === 'always' || (labelMode !== 'none' && nodes.length <= 16);
  const defs = svgNode(svg, 'defs', {});
  const arrow = svgNode(defs, 'marker', {
    id: 'arrow', viewBox: '0 0 10 10', refX: 8, refY: 5,
    markerWidth: 5, markerHeight: 5, orient: 'auto',
  });
  svgNode(arrow, 'path', {d: 'M 0 0 L 10 5 L 0 10 z', fill: 'var(--gutter)'});
  for (const node of nodes) node.edges = [];
  for (const node of nodes) {
    for (const imp of node.imports) {
      const target = byId.get(imp);
      if (target) {
        const line = svgNode(svg, 'line', {x1: node.x, y1: node.y, x2: target.x, y2: target.y, 'marker-end': 'url(#arrow)'});
        node.edges.push(line);
        target.edges.push(line);
      }
    }
  }
  function focusNode(node) {
    svg.querySelectorAll('line').forEach(line => { line.classList.add('muted'); line.classList.remove('focus'); });
    for (const line of node.edges) { line.classList.remove('muted'); line.classList.add('focus'); }
  }
  function clearFocus() {
    svg.querySelectorAll('line').forEach(line => { line.classList.remove('muted'); line.classList.remove('focus'); });
  }
  for (const node of nodes) {
    const link = zoom === 'directory'
      ? svgNode(svg, 'g', {'aria-label': node.label + ' directory'})
      : svgNode(svg, 'a', {href: '#' + encodeURIComponent('pkg-' + node.id), 'aria-label': node.label + ' package'});
    svgNode(link, 'title', {}, node.label + ' · ' + node.imports.length + ' imports · ' + (importers.get(node.id) || 0) + ' imported by');
    svgNode(link, 'circle', {cx: node.x, cy: node.y, r: 5});
    if (showLabels) {
      svgNode(link, 'text', {x: node.x, y: node.y, dy: -8, 'text-anchor': node.x < 0 ? 'end' : node.x > 0 ? 'start' : 'middle'}, node.label);
    }
    link.addEventListener('pointerenter', () => focusNode(node));
    link.addEventListener('pointerleave', clearFocus);
  }
}

document.querySelector('#heat-lens').addEventListener('change', drawHeatmap);
document.querySelector('#heat-zoom').addEventListener('change', () => {
  const zoom = document.querySelector('#heat-zoom').value;
  if (zoom === 'directory') heatScope = '';
  else if (zoom === 'package' && heatScope && heatScope.includes('/')) heatScope = dirOf(heatScope);
  drawHeatmap();
});
document.querySelector('#graph-zoom').addEventListener('change', drawGraph);
document.querySelector('#graph-labels').addEventListener('change', drawGraph);

const theme = document.querySelector('#theme');
if (theme) {
  theme.value = document.documentElement.dataset.theme || 'system';
  theme.addEventListener('change', () => {
    if (theme.value === 'light' || theme.value === 'dark') document.documentElement.dataset.theme = theme.value;
    else delete document.documentElement.dataset.theme;
    try { localStorage.setItem('overtruss-theme', theme.value); } catch (_) {}
  });
}

drawHeatmap();
drawGraph();
