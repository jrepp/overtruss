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
  for (const [key, value] of Object.entries(attributes)) node.setAttribute(key, value);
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
    svgNode(svg, 'line', {x1: 0, y1: 0, x2: 100*x, y2: 100*y});
    const link = svgNode(svg, 'a', {href: '#trusses'});
    svgNode(link, 'title', {}, family + ': ' + clean + ' of ' + (clean + findings) + ' clean');
    svgNode(link, 'text', {x: 108*x, y: 108*y, 'text-anchor': Math.abs(x)<.1 ? 'middle' : x>0 ? 'start' : 'end'}, family);
    link.addEventListener('click', () => {
      query.value = family;
      statusFilter.value = 'All';
      filterRules();
    });
  }
  svgNode(svg, 'polygon', {points: points.join(' '), 'pointer-events':'none'});
}
drawFamilies();

const fileRows = [...document.querySelectorAll('tr[data-file]')];
const coverage = JSON.parse(document.querySelector('#package-coverage').textContent) || {};
const occurrences = new Map();
for (const item of document.querySelectorAll('.rule[data-status="Findings"] li[data-source]')) {
  const path = item.dataset.source;
  occurrences.set(path, (occurrences.get(path) || 0) + 1);
}
const files = fileRows.map(row => {
  const {file, package: pkg, lines} = row.dataset;
  const path = pkg === '.' ? file : pkg + '/' + file;
  return {row, path, lines: Number(lines), coverage: coverage[pkg], count: occurrences.get(path) || 0};
}).filter(file => file.lines > 0).sort((a, b) => a.path.localeCompare(b.path));

function drawHeatmap() {
  const svg = document.querySelector('#file-tiles');
  const byCoverage = document.querySelector('#heat-lens').value === 'coverage';
  const key = document.querySelector('#heat-key');
  const info = document.querySelector('#tile-info');
  svg.replaceChildren();
  info.textContent = '';
  key.textContent = byCoverage
    ? 'Area shows file lines. Darker blue means higher package coverage. Gray means unmeasured.'
    : 'Area shows file lines in the active build. Darker blue means more reported occurrences per line. Select a file to inspect its connections.';
  if (byCoverage && document.querySelector('#coverage-note')) {
    key.textContent += ' ' + document.querySelector('#coverage-note').content.textContent;
  }
  if (!files.length) {
    key.textContent = 'No active build file measurements are available for this run.';
    return;
  }
  const peak = files.reduce((value, file) => Math.max(value, file.count / file.lines), 0);
  function tile(file, x, y, width, height) {
    const fraction = byCoverage ? file.coverage / 100 : peak ? file.count / file.lines / peak : 0;
    const shade = Number.isFinite(fraction)
      ? 'color-mix(in srgb, var(--accent) ' + (12 + 80*fraction) + '%, var(--panel))' : 'var(--line)';
    const detail = file.path + ' · ' + file.lines + ' lines · ' + (byCoverage
      ? (file.coverage === undefined ? 'coverage unmeasured' : file.coverage + '% package coverage')
      : file.count + ' reported occurrences');
    const link = svgNode(svg, 'a', {href: '#' + encodeURIComponent(file.row.id), 'aria-label': detail});
    svgNode(link, 'title', {}, detail);
    svgNode(link, 'rect', {x, y, width, height, fill: shade});
    if (width > 8 * file.row.dataset.file.length && height > 15) {
      svgNode(link, 'text', {x: x+4, y: y+12}, file.row.dataset.file);
    }
    for (const event of ['focus', 'pointerenter']) link.addEventListener(event, () => { info.textContent = detail; });
  }
  function partition(start, end, total, x, y, width, height) {
    if (end-start === 1) return tile(files[start], x, y, width, height);
    let split = start+1, left = files[start].lines;
    while (split < end-1 && Math.abs(left + files[split].lines - total/2) < Math.abs(left - total/2)) {
      left += files[split++].lines;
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
  partition(0, files.length, files.reduce((n,file) => n+file.lines, 0), 0, 0, 800, 320);
}
document.querySelector('#heat-lens').addEventListener('change', drawHeatmap);
drawHeatmap();
