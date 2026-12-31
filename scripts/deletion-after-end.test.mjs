// After "End the sandbox", the dialog stays busy until the deletion has its answer (cases of TH-2764 for #452, TON-430).
import { afterAll, beforeAll, describe, expect, test } from "bun:test";
import {chromium} from "playwright";
import { buildAppCss, hasChromium } from "./chat-motion-browser.mjs";
import {openPage} from "./projects-page-data.mjs";
let script,css,browser;
beforeAll(async()=>{
 if(!hasChromium())return;
 const entry=`
import {useState as reviewState} from "react";
import {createRoot} from "react-dom/client";
import {useDeleteAskingAboutSandbox} from "./thread/delete-with-sandbox";
import {ProjectSettingsTab} from "./projects/project-settings-tab";
import {useWorkspaceStore, useCore} from "@ton618/core";
import {forgetThread} from "../core/queries/thread-access-loss";
function Page(){
  const [pid,choose]=reviewState("p1");
  const a=useDeleteAskingAboutSandbox("thread"),b=useDeleteAskingAboutSandbox("captain");
  const {queryClient}=useCore();
  window.loss=id=>forgetThread(queryClient,id);
  const user=useWorkspaceStore(s=>s.lastUserId),ws=useWorkspaceStore(s=>s.activeWorkspaceId);
  const done=()=>window.completed++;
  return <div><output id="reader">{user}/{ws}</output>
    <button onClick={()=>a.remove("t1",done)}>Remove thread</button><button onClick={()=>b.remove("c1",done)}>Remove captain</button>
    <button onClick={()=>choose("p2")}>Open the other project</button>
    <ProjectSettingsTab key={pid} project={{id:pid,name:pid==="p1"?"Project A":"Project B",createdAt:"2026-11-01",locations:[],folders:[]}} onDeleted={done} />
  </div>;
}
window.completed=0;
createRoot(document.getElementById("root")).render(<Ton618WebApp apiBaseUrl={location.origin} wsBaseUrl="wss://fixture.invalid"/>);`;
 const app=await Bun.build({entrypoints:["./packages/views/web-app.tsx"],target:"browser",format:"esm",define:{"process.env.NODE_ENV":'"production"'},plugins:[{name:"deletion",setup(build){
 build.onLoad({filter:/\/views\/web-app\.tsx$/},async({path})=>({loader:"tsx",contents:(await Bun.file(path).text()).replace('<Ton618Routes />','<Page />')+entry}))
 }}]});
 if(!app.success)throw new AggregateError(app.logs);script=await app.outputs.find(x=>x.path.endsWith(".js")).text();
 css=await buildAppCss();browser=await chromium.launch();
},180_000);
afterAll(()=>browser?.close());
const me=(userId="a",ws="ws")=>({userId,name:userId,kind:"user",role:userId==="a"?"admin":"member",onboardedAt:"2026-12-01",activeWorkspaceId:ws,workspaces:[{id:ws,role:userId==="a"?"admin":"member",name:ws,kind:"team"}]});
const refusal=(id,text)=>({status:409,json:{code:"shared_sandbox_unsaved",message:text,error:text,details:{sandbox:id,threads:[{id:"t"+id,title:"Example "+id}],hidden:1}}});
const responseA=refusal("A","Nothing was deleted. Save now."),responseB=refusal("B","Nothing was deleted. Please save file-from-B.md"),fileA=refusal("A","Nothing was deleted. Please save file-from-A.md");
const pathOf={thread:"/api/threads/t1",captain:"/api/bots/c1",project:"/api/projects/p1"};
async function start(what,answer={status:204},confirmA=false){
 const gate=Promise.withResolvers(),began=Promise.withResolvers(),reads=[],actions=[];
 const data={"/api/projects/p1/git-address":{canEdit:true,check:{ok:true,message:"Ready"}},"/api/auth/me":me(),"/api/auth/providers":{localMode:false},"/api/workspaces":me().workspaces,"/api/bootstrap":{user:{id:"a"},workspace:me().workspaces[0]}};
 const t=await openPage(browser,{script,css,path:"/settings/usage",data,onRequest:async({method,path})=>{
  if(path==="/api/projects/p2/git-address")return {json:{canEdit:true,check:{ok:true,message:"Ready"}}};
  if(method==="DELETE"){
    actions.push(path);if(actions.length===2){began.resolve();await gate.promise;return answer}
    return actions.length>2?refusal("C","A separate deletion"):responseA;
  }
  if(path.startsWith("/api/cloud/sandboxes/")){
   if(data["/api/auth/me"].userId!=="a")return {status:404,json:{code:"not_found",message:"sandbox not found"}};
   const id=path.split("/")[4];reads.push([method,id]);if(method==="POST")return {json:{id,state:"killed",display:"ended"}};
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
  if(confirmA){await click("End the sandbox");await dialog.getByText("Confirm: end",{exact:true}).waitFor()}

  await click("End the sandbox");await dialog.getByText("Confirm: end",{exact:true}).waitFor();
  await click("Confirm: end");await began.promise;
  return {p,dialog,errors:t.errors,click,reads,actions,finish:async()=>{gate.resolve();await p.waitForTimeout(330)},close:async()=>{gate.resolve();await t.close()}};
 }catch(e){gate.resolve();await t.close();throw e}
}
describe.skipIf(!hasChromium())("the deletion following End",()=>{
 for(const what of ["thread","captain","project"]) for(const result of ["new","success"]){
  test(what+" after End waits for deletion, "+result,async()=>{
   const t=await start(what,result==="new"?responseB:{status:204});
   try{
    await t.dialog.getByText("Ending…").waitFor();
    expect(await t.dialog.getByRole("button",{name:/Save now/}).isDisabled()).toBe(true);
    await t.p.keyboard.press("Escape");await t.p.waitForTimeout(150);expect(await t.dialog.isVisible()).toBe(true);
    expect(t.actions).toEqual([pathOf[what],pathOf[what]]);await t.finish();
    if(result==="new"){
     await t.click("End the sandbox");await t.dialog.getByText("Confirm: end",{exact:true}).waitFor();
     expect(t.reads.filter(e=>e[0]==="POST")).toEqual([["POST","A"]]);expect(t.reads.at(-1)).toEqual(["GET","B"]);
     expect(await t.p.evaluate(()=>window.completed)).toBe(0);
    }else{
     await t.dialog.waitFor({state:"hidden"});expect(await t.p.evaluate(()=>window.completed)).toBe(1);
    }
    expect(t.errors).toEqual([]);
   }finally{await t.close()}
  });
 }
});
