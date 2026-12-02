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
 button.onclick=()=>{query.value=name;statusFilter.value='All';filterRules();query.focus()};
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
