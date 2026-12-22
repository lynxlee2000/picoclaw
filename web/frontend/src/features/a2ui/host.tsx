import sdk from "@modelcontextprotocol/ext-apps/app-with-deps?raw"
import { useCallback, useState } from "react"
import { createRoot } from "react-dom/client"

import "@/i18n"
import "@/index.css"

import {
  type SurfaceAction,
  type SurfaceContent,
  basicID,
  customID,
  mcpID,
} from "./protocol"
import A2uiView from "./surface"

// Development-only demonstration. The app code and SDK execute exclusively
// inside the official sandbox, with no tool grants or network access.
const counter = `<button type="button" disabled>0</button><script type="module">
const moduleUrl=URL.createObjectURL(new Blob([${JSON.stringify(sdk).replaceAll("<", "\\u003c")}],{type:"text/javascript"}))
const {App}=await import(moduleUrl)
URL.revokeObjectURL(moduleUrl)
const app=new App({name:"Counter",version:"1.0.0"},{})
const button=document.querySelector("button")
await app.connect()
button.disabled=false
button.onclick=async()=>{
  const count=Number(button.textContent)+1
  button.textContent=String(count)
  await app.updateModelContext({structuredContent:{count}})
}
</script>`
const sample: SurfaceContent = {
  revision: "1",
  a2ui_operations: [
    {
      version: "1.0",
      createSurface: { surfaceId: "demo", catalogId: basicID },
    },
    {
      version: "1.0",
      updateComponents: {
        surfaceId: "demo",
        components: [
          {
            id: "root",
            component: "Column",
            children: [
              "name",
              "send",
              "chart",
              "count",
              "app",
              "table",
              "diff",
            ],
          },
          {
            id: "name",
            component: "TextField",
            label: "Name",
            value: { "@path": "/name" },
          },
          {
            id: "send",
            component: "Button",
            child: "caption",
            variant: "primary",
            action: {
              event: {
                name: "submit",
                context: { name: { "@path": "/name" } },
              },
            },
          },
          { id: "caption", component: "Text", text: "Submit" },
          {
            id: "chart",
            component: "Chart",
            "@catalogId": customID,
            title: "Requests",
            kind: "bar",
            data: [1, 4, 3],
            labels: ["Mon", "Tue", "Wed"],
          },
          {
            id: "count",
            component: "Metric",
            "@catalogId": customID,
            title: "App count",
            value: { "@path": "/count" },
          },
          {
            id: "app",
            component: "McpApp",
            "@catalogId": mcpID,
            title: "Counter",
            data: { paths: { count: "/count", modelContext: "/context" } },
            htmlContent: counter,
          },
          {
            id: "table",
            component: "Table",
            "@catalogId": customID,
            columns: ["Day", "Requests"],
            rows: [
              ["Mon", 1],
              ["Tue", 4],
              ["Wed", 3],
            ],
            sortable: true,
          },
          {
            id: "diff",
            component: "Diff",
            "@catalogId": customID,
            before: "Monday",
            after: "Tuesday",
          },
        ],
      },
    },
    {
      version: "1.0",
      updateDataModel: {
        surfaceId: "demo",
        path: "/",
        value: { name: "PicoClaw", count: 0 },
      },
    },
  ],
}
export function App() {
  const [action, setAction] = useState<SurfaceAction>()
  const submit = useCallback((_s: string, _r: string, event: SurfaceAction) => {
    setAction(event)
    return true
  }, [])
  return (
    <div className="mx-auto max-w-3xl p-4">
      <A2uiView sessionId="demo" content={sample} submit={submit} />
      {action && <output>{JSON.stringify(action)}</output>}
    </div>
  )
}
createRoot(document.getElementById("root")!).render(<App />)
