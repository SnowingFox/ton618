// Deleting threads from the sidebar, which stays mounted on every page (found by TH-2764 in the review of #452, TON-430).
// The real shell, router, thread page and sidebar. Two synthetic threads, no live API.
// Hold the original requests until the user has chosen Delete on B. Check the actual target of the confirmation.
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import {chromium} from "playwright";
import {buildAppCss, hasChromium} from "./chat-motion-browser.mjs";
import {openPage} from "./projects-page-data.mjs";
let script,css,browser;
beforeAll(async()=>{
 if(!hasChromium())return;
 const app=await Bun.build({entrypoints:["./packages/views/web-app.tsx"],target:"browser",format:"esm",define:{"process.env.NODE_ENV":'"production"'},plugins:[{name:"real",setup(build){
 build.onLoad({filter:/\/views\/web-app\.tsx$/},async({path})=>({loader:"tsx",contents:(await Bun.file(path).text())+'\nimport {createRoot} from "react-dom/client";createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid"/>);'}))
 }}]});
 if(!app.success)throw new AggregateError(app.logs);
 script=await app.outputs.find(x=>x.path.endsWith(".js")).text();
 css=await buildAppCss();browser=await chromium.launch();
},180_000);
afterAll(()=>browser?.close());
const user={userId:"a",name:"Al",kind:"user",role:"admin",onboardedAt:"2026-12-01",activeWorkspaceId:"ws",workspaces:[{id:"ws",role:"admin",name:"Workshop",kind:"team"}]};
const disk=id=>({status:409,json:{code:"sandbox_has_work",message:"Work on disk",error:"Work on disk",details:{disks:[{id:"disk-"+id,use:1,failure:0}]}}});
const shared=id=>({status:409,json:{code:"shared_sandbox_unsaved",message:"Work not saved",error:"Work not saved",details:{sandbox:"disk-"+id,threads:[{id,title:"Thread "+id}],hidden:1}}});
async function exercise(first,second,body){
 const now=new Date().toISOString();
 const threads=["A","B"].map((id,n)=>({id,code:"TH-"+(n+1),pinned:true,title:"Thread "+id,createdAt:now,updatedAt:now,lastActivityAt:now,workspaceId:"ws",targetId:"local",modelKey:"m",routeId:"r",harness:"claude-code",cwd:"/repo",createdByUserId:"a",status:"idle",permissionMode:"default"}));
 const data={"/api/auth/whoami":user,"/api/auth/me":user,"/api/auth/providers":{localMode:false},"/api/workspaces":user.workspaces,"/api/bootstrap":{user:{id:"a"},workspace:user.workspaces[0]},"/api/threads":threads,"/api/cloud":{enabled:true,sizes:[],limits:{}},"/api/fleet/summary":{threads:[],captains:[],totalThreads:0,workingCount:0}};
 for(const t of threads)data["/api/threads/"+t.id]={thread:t,latestSeq:1,totalTurns:1,turns:[{id:"turn-"+t.id,threadId:t.id,userMessage:"Question "+t.id,senderUserId:"a",harness:"claude-code",modelKey:"m",routeId:"r",status:"completed",startedAt:now,completedAt:now}],blocks:[]};
 const gates=[Promise.withResolvers(),Promise.withResolvers()],deletes=[];
 const saves=[];
 const t=await openPage(browser,{script,css,path:"/threads/A",data,onRequest:async({method,path})=>{
  if(/\/(git|context|prs|status)$/.test(path))return {status:404,json:{code:"not_found",message:"Not available"}};
  if(method==="POST" && path.endsWith("/save")){saves.push(path);return {json:{id:path.split("/")[4],display:"paused",state:"paused"}}}
  if(method==="DELETE"){
   const n=deletes.push(path)-1;if(n===0){await gates[0].promise;return first}
   if(n===1&&second){await gates[1].promise;return second}
   return {status:204};
  }
 }});
 const p=t.page;p.setDefaultTimeout(3500);
 const row=id=>p.locator('[data-flip-key="thread:'+id+'"]');
 const remove=async id=>{await row(id).hover(); const r=p.waitForRequest(r=>r.method()==="DELETE");await row(id).getByLabel("Delete thread").click();await r};
 const respond=async i=>{const r=p.waitForResponse(r=>r.request().method()==="DELETE");gates[i].resolve();await r;await p.waitForTimeout(250)};
 try{
  await row("A").waitFor();await remove("A");await row("B").getByTitle("Thread B").click();await p.waitForURL("**/threads/B");
  if(second)await remove("B");
  await body({p,respond,deletes,saves});expect(t.errors).toEqual([]);
 }catch(e){console.log(p.url(),deletes,t.errors,(await p.locator("body").innerText()).slice(-520));throw e}
 finally{gates.forEach(g=>g.resolve());await t.close()}
}
describe.skipIf(!hasChromium())("deleting from the real sidebar",()=>{
 test("late success on A keeps the page of B",()=>exercise({status:204},null,async({p,respond})=>{await respond(0);expect(new URL(p.url()).pathname).toBe("/threads/B")}));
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
