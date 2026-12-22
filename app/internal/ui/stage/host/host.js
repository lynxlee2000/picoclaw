import {
  AppBridge,
  PostMessageTransport,
} from "@modelcontextprotocol/ext-apps/app-bridge";
import { z } from "zod";
const frame = document.querySelector("iframe");
const post = async (path, body) => {
  const response = await fetch(path, {
    method: "POST",
    headers: { "X-Surface": document.documentElement.dataset.key },
    body: JSON.stringify(body),
  });
  if (!response.ok) throw Error("Resource denied");
  return response.json();
};
const bridge = new AppBridge(
  null,
  { name: "PicoBot", version: "1.0.0" },
  { serverTools: {} },
  { hostContext: { displayMode: "inline" } },
);
let ready = false;
const update = (data) => {
  if (!ready) return;
  for (const [key, value] of Object.entries(data)) {
    if (key === "toolInput") bridge.sendToolInput({ arguments: value ?? {} });
    else if (key === "toolResult")
      bridge.sendToolResult(value ?? { content: [] });
    else
      bridge.notification({
        method: "ui/notifications/data-model-update",
        params: { key, value },
      });
  }
};
bridge.oninitialized = async () => {
  ready = true;
  update(await post("/read", {}));
};
bridge.oncalltool = async (params) => {
  const res = await post("/tool", params);
  if (res.error) throw Error(res.error.message);
  return res.result || res;
};
bridge.onupdatemodelcontext = async (params) =>
  post("/notify", { name: "ui/update-model-context", arguments: params });
bridge.onmessage = async (params) =>
  post("/notify", { name: "ui/message", arguments: params });
bridge.setNotificationHandler(
  z.object({
    method: z.literal("ui/notifications/data-model-change"),
    params: z.object({ key: z.string(), value: z.unknown() }),
  }),
  ({ params }) => post("/write", params),
);
bridge.onsizechange = ({ height }) => height && post("/height", { height });
window.mygo?.on("surface-data", update);
window.addEventListener("pagehide", () => bridge.close(), { once: true });
bridge
  .connect(new PostMessageTransport(frame.contentWindow, frame.contentWindow))
  .then(() => {
    frame.src = "/resource";
  });
