// A refused deletion of work in a shared sandbox, in the real app shell: what it says leaves with its reader, and a second
// refusal is about its own sandbox (found by TH-2764 in the review of #452, TON-430).
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import {chromium} from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import {openPage} from "./projects-page-data.mjs";
let script,css,browser;
beforeAll(async()=>{
 if(!hasChromium())return;
 const entry=`
import {createRoot} from "react-dom/client";
import {useDeleteAskingAboutSandbox} from "./thread/delete-with-sandbox";
import {ProjectSettingsTab} from "./projects/project-settings-tab";
import {useWorkspaceStore, useCore} from "@ton618/core";
import {forgetThread} from "../core/queries/thread-access-loss";
function Page(){
  const a=useDeleteAskingAboutSandbox("thread"),b=useDeleteAskingAboutSandbox("captain");
  const {queryClient}=useCore();
  window.loss=id=>forgetThread(queryClient,id);
  const user=useWorkspaceStore(s=>s.lastUserId),ws=useWorkspaceStore(s=>s.activeWorkspaceId);
  const done=()=>window.completed++;
  return <div><output id="reader">{user}/{ws}</output>
    <button onClick={()=>a.remove("t1",done)}>Remove thread</button><button onClick={()=>b.remove("c1",done)}>Remove captain</button>
    <ProjectSettingsTab project={{id:"p1",name:"Project A",createdAt:"2026-11-01",locations:[],folders:[]}} onDeleted={done} />
  </div>;
}
window.completed=0;
createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid"/>);`;
 const app=await Bun.build({entrypoints:["./packages/views/web-app.tsx"],target:"browser",format:"esm",define:{"process.env.NODE_ENV":'"production"'},plugins:[{name:"deletion",setup(build){
 build.onLoad({filter:/\/views\/web-app\.tsx$/},async({path})=>({loader:"tsx",contents:(await Bun.file(path).text()).replace('<Ton618Routes />','<Page />')+entry}))
 }}]});
 if(!app.success)throw new AggregateError(app.logs);script=await app.outputs.find(x=>x.path.endsWith(".js")).text();
 css=await buildAppCss();browser=await chromium.launch();
},60000);
afterAll(()=>browser?.close());
const me=(userId="a",ws="ws")=>({userId,name:userId,kind:"user",role:userId==="a"?"admin":"member",onboardedAt:"2026-12-01",activeWorkspaceId:ws,workspaces:[{id:ws,role:userId==="a"?"admin":"member",name:ws,kind:"team"}]});
const refusal=(id,text)=>({status:409,json:{code:"shared_sandbox_unsaved",message:text,error:text,details:{sandbox:id,threads:[{id:"t"+id,title:"Example "+id}],hidden:1}}});
const responseA=refusal("A","Nothing was deleted. Save now."),responseB=refusal("B","Nothing was deleted. Please save file-from-B.md"),fileA=refusal("A","Nothing was deleted. Please save file-from-A.md");
const pathOf={thread:"/api/threads/t1",captain:"/api/bots/c1",project:"/api/projects/p1"};
async function start(what,answer={status:204}){
 const gate=Promise.withResolvers(),began=Promise.withResolvers(),reads=[],actions=[];
 const data={"/api/projects/p1/git-address":{canEdit:true,check:{ok:true,message:"Ready"}},"/api/auth/me":me(),"/api/auth/providers":{localMode:false},"/api/workspaces":me().workspaces,"/api/bootstrap":{user:{id:"a"},workspace:me().workspaces[0]}};
 const t=await openPage(browser,{script,css,path:"/settings/usage",data,onRequest:async({method,path})=>{
  if(method==="DELETE"){
    actions.push(path);if(actions.length===2){began.resolve();await gate.promise;return answer}
    return responseA;
  }
  if(path.startsWith("/api/cloud/sandboxes/")){
   if(data["/api/auth/me"].userId!=="a")return {status:404,json:{code:"not_found",message:"sandbox not found"}};
   const id=path.split("/")[4];reads.push([method,id]);
   return {json:{sandbox:{id,display:"paused",state:"paused",savesFirst:true,useCount:1,used:true,wasShared:true,thread:{id:"t"+id,title:"Main "+id},sharedHidden:1},events:[],canManage:true}};
  }
  if(path==="/api/cloud")return {json:{enabled:true,sizes:[],limits:{}}};
 }});
 const p=t.page;p.setDefaultTimeout(3500);
 const dialog=p.locator('[data-slot="shared-work-dialog"]');
 const click=name=>p.getByRole("button",{name,exact:true}).click();
 const startDelete=async(which)=>{
  if(which==="project"){
   await click("Delete project");await p.getByRole("dialog").getByRole("button",{name:"Delete project"}).click();
  }else await click("Remove "+which);
  await dialog.waitFor();
 };
 const switchTo=async(which)=>{
  const next=which==="person"?me("b","ws"):me("a","other");
  data["/api/auth/me"]=next;data["/api/workspaces"]=next.workspaces;
  await p.evaluate(()=>window.dispatchEvent(new StorageEvent("storage",{key:"ton618.activeWorkspaceId"})));
  await p.waitForFunction(v=>document.querySelector("#reader")?.textContent===v,next.userId+"/"+next.activeWorkspaceId);
  await p.waitForTimeout(160);
 };
 try{
  await p.locator("#reader").waitFor();await startDelete(what);
  const req=p.waitForRequest(r=>r.method()==="DELETE"&&new URL(r.url()).searchParams.get("save")==="1");
  await click("Save now, then delete the "+what);await req;await began.promise;
  const done=()=>p.waitForResponse(r=>r.request().method()==="DELETE"&&r.url().includes("save=1"));
  return {p,close:async()=>{gate.resolve();await t.close()},click,switchTo,dialog,reads,actions,startDelete,errors:t.errors,
    finish:async()=>{const result=done();gate.resolve();await result;await p.waitForTimeout(260)}};
 }catch(e){console.log(t.errors,(await p.locator("body").innerText()).slice(0,320));gate.resolve();await t.close();throw e}
}
describe.skipIf(!hasChromium())("a refused deletion, its reader and its sandbox", () => {
for(const kind of ["thread","captain","project"])for(const who of ["person","workspace"]){
 test(kind+" ignores late success after changing "+who,async()=>{
  const t=await start(kind);
  try{await t.switchTo(who);await t.finish();
   expect(t.actions).toEqual([pathOf[kind],pathOf[kind]]);expect(await t.p.evaluate(()=>window.completed)).toBe(0);
   expect(await t.p.locator("body").innerText()).not.toMatch(/Thread deleted|Captain deleted|Deleted project/);
   expect(t.errors).toEqual([]);
  }finally{await t.close()}
 });
}
for(const who of ["person","workspace"]){
 test("a file in a second refusal leaves when changing "+who,async()=>{
  const t=await start("thread",fileA);
  try{await t.finish();await t.dialog.getByText(/file-from-A/).waitFor();await t.switchTo(who);await t.p.waitForTimeout(1200);
   expect(await t.p.getByText(/file-from-A/).isVisible()).toBe(false);
  }finally{await t.close()}
 });
 if(who==="workspace") test("an old success does not close a new question after changing "+who,async()=>{
  const t=await start("thread");
  try{await t.switchTo(who);await t.dialog.waitFor({state:"detached"});await t.startDelete("captain");await t.finish();
   expect(await t.dialog.isVisible()).toBe(true);
  }finally{await t.close()}
 });
}
test("when a project save reaches disk B and fails there, End asks about B",async()=>{
 const t=await start("project",responseB);
 try{await t.finish();await t.dialog.getByText(/file-from-B/).waitFor();await t.click("End the sandbox");
  await t.dialog.getByText("Confirm: end",{exact:true}).waitFor();expect(t.reads.at(-1)).toEqual(["GET","B"]);
 }finally{await t.close()}
},30_000);
test("a later loss of access to B drops B's file from the open refusal",async()=>{
 const t=await start("project",responseB);
 try{await t.finish();await t.dialog.getByText(/file-from-B/).waitFor();
  await t.p.evaluate(()=>window.loss("tB"));await t.p.waitForTimeout(180);
  expect(await t.p.getByText(/file-from-B/).isVisible()).toBe(false);
 }finally{await t.close()}
});

for(const who of ["person","workspace"]){
 test("a refusal delivered after changing "+who+" stays out",async()=>{
  const t=await start("thread",fileA);
  try{await t.switchTo(who);await t.finish();expect(await t.p.getByText(/file-from-A/).isVisible()).toBe(false);
   expect(await t.p.evaluate(()=>window.completed)).toBe(0);
  }finally{await t.close()}
 });
}
test("a refusal about the original disk goes away on loss of its thread",async()=>{
 const t=await start("project",fileA);
 try{await t.finish();await t.dialog.getByText(/file-from-A/).waitFor();await t.p.evaluate(()=>window.loss("tA"));await t.p.waitForTimeout(240);
 expect(await t.p.getByText(/file-from-A/).isVisible()).toBe(false);
 }finally{await t.close()}
},30_000);
test("a direct change of person releases a pending dialog even before the reply",async()=>{
 const t=await start("thread");
 try{await t.switchTo("person");await t.p.waitForTimeout(1200);const old=await t.dialog.isVisible();await t.finish();expect(old).toBe(false);
 }finally{await t.close()}
});
});
