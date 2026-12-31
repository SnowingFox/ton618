// Deleting threads from the sidebar, which stays mounted on every page (found by TH-2764 in the review of #452, TON-430).
// The real shell, router, thread page and sidebar. Two synthetic threads, no live API.
// Hold the original requests until the user has chosen Delete on B. Check the actual target of the confirmation.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import {chromium} from "playwright";
import {buildAppCss, hasChromium} from "./chat-motion-browser.mjs";
import {LATE_ANSWER,answerAt,answerHeld,expectStayed} from "./late-answer.mjs";
import {openPage} from "./projects-page-data.mjs";
let script,css,browser;
beforeAll(async()=>{
 if(!hasChromium())return;
 const app=await Bun.build({entrypoints:["./packages/views/web-app.tsx"],target:"browser",format:"esm",define:{"process.env.NODE_ENV":'"production"'},plugins:[{name:"real",setup(build){
 build.onLoad({filter:/\/views\/web-app\.tsx$/},async({path})=>({loader:"tsx",contents:(await Bun.file(path).text())+'\nimport {createRoot} from "react-dom/client";createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid"/>);'}))
 }}]});
 if(!app.success)throw new AggregateError(app.logs);
 script=LATE_ANSWER+await app.outputs.find(x=>x.path.endsWith(".js")).text();
 css=await buildAppCss();browser=await chromium.launch();
},180_000);
afterAll(()=>browser?.close());
const user={userId:"a",name:"Al",kind:"user",role:"admin",onboardedAt:"2026-12-01",activeWorkspaceId:"ws",workspaces:[{id:"ws",role:"admin",name:"Workshop",kind:"team"}]};
const disk=id=>({status:409,json:{code:"sandbox_has_work",message:"Work on disk",error:"Work on disk",details:{disks:[{id:"disk-"+id,use:1,failure:0}]}}});
const shared=id=>({status:409,json:{code:"shared_sandbox_unsaved",message:"Work not saved",error:"Work not saved",details:{sandbox:"disk-"+id,threads:[{id,title:"Thread "+id}],hidden:1}}});
const row=(p,id)=>p.locator('[data-flip-key="thread:'+id+'"]');
/** Opens the app on thread A, with B beside it in the sidebar. `answer(n)` gives the answer to the deletion number n. */
async function openThreads(answer,sockets){
 const now=new Date().toISOString();
 const threads=["A","B"].map((id,n)=>({id,code:"TH-"+(n+1),pinned:true,title:"Thread "+id,createdAt:now,updatedAt:now,lastActivityAt:now,workspaceId:"ws",targetId:"local",modelKey:"m",routeId:"r",harness:"claude-code",cwd:"/repo",createdByUserId:"a",status:"idle",permissionMode:"default"}));
 const data={"/api/auth/whoami":user,"/api/auth/me":user,"/api/auth/providers":{localMode:false},"/api/workspaces":user.workspaces,"/api/bootstrap":{user:{id:"a"},workspace:user.workspaces[0]},"/api/threads":threads,"/api/cloud":{enabled:true,sizes:[],limits:{}},"/api/fleet/summary":{threads:[],captains:[],totalThreads:0,workingCount:0}};
 for(const t of threads)data["/api/threads/"+t.id]={thread:t,latestSeq:1,totalTurns:1,turns:[{id:"turn-"+t.id,threadId:t.id,userMessage:"Question "+t.id,senderUserId:"a",harness:"claude-code",modelKey:"m",routeId:"r",status:"completed",startedAt:now,completedAt:now}],blocks:[]};
 const deletes=[],saves=[],gone=new Set();
 const t=await openPage(browser,{script,css,path:"/threads/A",data,sockets,onRequest:async({method,path})=>{
  if(/\/(git|context|prs|status)$/.test(path))return {status:404,json:{code:"not_found",message:"Not available"}};
  if(gone.has(path.split("/")[3]))return {status:404,json:{code:"not_found",message:"thread not found"}};
  if(method==="POST" && path.endsWith("/save")){saves.push(path);return {json:{id:path.split("/")[4],display:"paused",state:"paused"}}}
  if(method==="DELETE")return await answer(deletes.push(path)-1)??{status:204};
 }});
 const p=t.page;p.setDefaultTimeout(3500);
 const remove=async id=>{await row(p,id).hover(); const r=p.waitForRequest(r=>r.method()==="DELETE");await row(p,id).getByLabel("Delete thread").click();await r};
 const forget=id=>{delete data["/api/threads/"+id];gone.add(id);data["/api/threads"]=threads.filter(x=>x.id!==id)};
 return {...t,p,deletes,saves,remove,forget};
}
async function exercise(first,second,body){
 const gates=[Promise.withResolvers(),Promise.withResolvers()];
 const t=await openThreads(async n=>{
  if(n===0){await gates[0].promise;return first}
  if(n===1&&second){await gates[1].promise;return second}
 });
 const {p,deletes,saves,remove}=t;
 const respond=async i=>{const r=p.waitForResponse(r=>r.request().method()==="DELETE");gates[i].resolve();await r;await p.waitForTimeout(250)};
 try{
  await row(p,"A").waitFor();await remove("A");await row(p,"B").getByTitle("Thread B").click();await p.waitForURL("**/threads/B");
  if(second)await remove("B");
  await body({p,respond,deletes,saves});expect(t.errors).toEqual([]);
 }catch(e){console.log(p.url(),deletes,t.errors,(await p.locator("body").innerText()).slice(-520));throw e}
 finally{gates.forEach(g=>g.resolve());await t.close()}
}
describe.skipIf(!hasChromium())("deleting from the real sidebar",()=>{
 // The answer for A comes when the address is B's and A is still drawn (TON-538).
 const refused={status:500,json:{code:"internal",message:"The server could not delete it",error:"The server could not delete it"}};
 for(const from of ["sidebar","page"])for(const [what,answer,says] of [
  ["late success on A",{status:204},"Thread deleted"],
  ["late failure on A",refused,"The server could not delete it"],
  ["late question about the disk of A",disk("A"),"The thread wasn't deleted: work in its cloud sandbox isn't saved."],
  ["late question about the shared sandbox of A",shared("A"),"The thread wasn't deleted: work in its cloud sandbox isn't saved."],
 ])test(what+" keeps the page of B, deleted from the "+from,async()=>{
  const t=await openThreads(()=>answer);const {p}=t;
  try{
   await p.getByText("Question A").first().waitFor();await answerAt(p,"/threads/B");
   if(from==="sidebar")await t.remove("A");
   else{await p.getByRole("button",{name:"Thread actions"}).click();await p.getByRole("menuitem",{name:"Delete thread",exact:true}).click()}
   await answerHeld(p);await row(p,"B").getByTitle("Thread B").click();
   await p.getByText(says,{exact:true}).waitFor();await p.getByText("Question B").first().waitFor();
   await expectStayed(p,"/threads/B","Question A");
   expect(await p.getByRole("dialog").count()).toBe(0);expect(t.deletes).toEqual(["/api/threads/A"]);expect(t.errors).toEqual([]);
  }finally{await t.close()}
 });
 for(const from of ["sidebar","page"])test("a person who still has A open goes to a new thread, deleted from the "+from,async()=>{
  const t=await openThreads(()=>undefined);const {p}=t;
  try{
   await p.getByText("Question A").first().waitFor();
   if(from==="sidebar")await t.remove("A");
   else{await p.getByRole("button",{name:"Thread actions"}).click();await p.getByRole("menuitem",{name:"Delete thread",exact:true}).click()}
   await p.waitForURL("**/new");expect(t.errors).toEqual([]);
  }finally{await t.close()}
 });
 // Back on A, whose page is not drawn yet (TON-643): it goes on, and a question that would close at once is a notice.
 for(const from of ["sidebar","page"])for(const [what,answer,says,path] of [
  ["success",{status:204},"Thread deleted","/new"],
  ["question about the disk",disk("A"),"The thread wasn't deleted: work in its cloud sandbox isn't saved.","/threads/A"],
 ])test("a late "+what+" for A, after a look at B and back, deleted from the "+from,async()=>{
  const t=await openThreads(()=>answer);const {p}=t;
  try{
   await p.getByText("Question A").first().waitFor();await answerAt(p,"not yet");
   if(from==="sidebar")await t.remove("A");
   else{await p.getByRole("button",{name:"Thread actions"}).click();await p.getByRole("menuitem",{name:"Delete thread",exact:true}).click()}
   await answerHeld(p);await row(p,"B").getByTitle("Thread B").click();await p.getByText("Question B").first().waitFor();
   await answerAt(p,"/threads/A");await row(p,"A").getByTitle("Thread A").click();
   await p.getByText(says,{exact:true}).waitFor();await p.waitForURL("**"+path);await p.waitForTimeout(150);
   const late=await p.evaluate(()=>window.lateAnswer);expect(late.given).toBe(1);expect(late.drawn).toContain("Question B");
   expect(new URL(p.url()).pathname).toBe(path);expect(await p.getByRole("dialog").count()).toBe(0);expect(t.errors).toEqual([]);
  }finally{await t.close()}
 });
 test("A deleted in another tab moves nobody, on B or on A",async()=>{
  for(const open of ["B","A"]){
   const sockets=[],t=await openThreads(()=>undefined,sockets);const {p}=t;
   try{
    await p.getByText("Question A").first().waitFor();
    if(open==="B"){await row(p,"B").getByTitle("Thread B").click();await p.getByText("Question B").first().waitFor()}
    await answerAt(p,"");t.forget("A");
    for(const s of sockets)if(new URL(s.url()).pathname==="/ws/events")s.send(JSON.stringify({type:"thread.deleted",workspaceId:"ws",threadId:"A"}));
    await row(p,"A").waitFor({state:"detached"});
    await p.getByText(open==="B"?"Question B":"This thread was deleted, or it isn't shared with you.").first().waitFor();
    expect(await p.evaluate(()=>window.lateAnswer.addresses)).toEqual([]);
    expect(new URL(p.url()).pathname).toBe("/threads/"+open);expect(t.errors).toEqual([]);
   }finally{await t.close()}
  }
 });
 for(const [what,reason,slot,button] of [["one disk",disk,"delete-sandbox-dialog","Delete both"],["shared",shared,"shared-work-dialog","Save now, then delete the thread"]]){
  test(what+" late first refusal of A does not ask on B",()=>exercise(reason("A"),null,async({p,respond})=>{await respond(0);expect(await p.locator('[data-slot="'+slot+'"]').isVisible()).toBe(false)}));
  for(const first of [0,1])test(what+" delete A, open B, delete B, "+(first===0?"A":"B")+" responds first",()=>exercise(reason("A"),reason("B"),async({p,respond,deletes,saves})=>{
   await respond(first);await respond(1-first);
   const last=p.waitForRequest(r=>r.method()==="DELETE");await p.getByRole("button",{name:button,exact:true}).click();const url=new URL((await last).url());
   console.log("Original requests",deletes.slice(0,2),"confirmation",url.pathname,Array.from(url.searchParams.entries()),"separate saves",saves);
   expect(url.pathname).toBe("/api/threads/B");
   // Before #452 the Save button sent a separate POST, then an ordinary DELETE.
   if(saves.length){expect(saves).toEqual(["/api/cloud/sandboxes/disk-B/save"]);return}
   expect(url.searchParams.get(what==="shared"?"save":"disks")).toBe(what==="shared"?"1":"disk-B:1:0");
  }));
 }
 // The question names nothing, so it must not outlive the page or the click that it belongs to.
 for(const [what,reason,slot] of [["one disk",disk,"delete-sandbox-dialog"],["shared",shared,"shared-work-dialog"]]){
  test(what+" an open question of A closes when the person goes to B",()=>exercise(reason("A"),null,async({p,respond})=>{
   await p.evaluate(()=>history.back());await p.waitForURL("**/threads/A");
   await respond(0);await p.locator('[data-slot="'+slot+'"]').waitFor();
   await p.evaluate(()=>history.forward());await p.waitForURL("**/threads/B");
   await p.locator('[data-slot="'+slot+'"]').waitFor({state:"detached"});
  }));
 }
 test("a save for A that ends after the person went to B deletes nothing else and stays on B",()=>exercise(shared("A"),{status:204},async({p,respond,deletes})=>{
  // The second request here is the deletion of B, and it succeeds first.
  await respond(1);expect(deletes).toEqual(["/api/threads/A","/api/threads/B"]);
  await respond(0);expect(await p.locator('[data-slot="shared-work-dialog"]').isVisible()).toBe(false);
  expect(deletes).toEqual(["/api/threads/A","/api/threads/B"]);
  await p.getByText("The other thread wasn't deleted: work in its cloud sandbox isn't saved.").waitFor();
 }));
});
