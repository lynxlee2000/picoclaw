import { fireEvent, render, screen } from "@testing-library/react"
import { expect, it } from "vitest"

import { type SurfaceContent, basicID, customID } from "./protocol"
import A2uiView from "./surface"

it("accepts Gateway and web images and selects a row before its bound path exists", async () => {
  const urls = [
    "/pico/media/asset-42",
    "http://example.org/image",
    "https://example.org/preview",
    "javascript:alert(1)",
    "/pico/media/../api",
    "//example.org/unsafe",
    "/pico/media/%2e%2e",
    "https://user:pass@example.org/private",
  ]
  const content: SurfaceContent = {
    revision: "current",
    a2ui_operations: [
      {
        version: "1.0",
        createSurface: {
          surfaceId: "picker",
          catalogId: basicID,
          components: [
            {
              id: "root",
              component: "Column",
              children: ["media", "selected"],
            },
            {
              id: "media",
              component: "MediaList",
              "@catalogId": customID,
              value: { "@path": "/selected" },
              items: urls.map((image, i) => ({ title: "Item " + i, image })),
            },
            {
              id: "selected",
              component: "Metric",
              "@catalogId": customID,
              value: { "@path": "/selected" },
            },
          ],
        },
      },
    ],
  }
  const { container } = render(
    <A2uiView content={content} sessionId="test" submit={() => true} />,
  )
  fireEvent.click(await screen.findByRole("button", { name: "Item 2" }))
  expect(
    [...container.querySelectorAll("img")].map((image) =>
      image.getAttribute("src"),
    ),
  ).toEqual(urls.slice(0, 3))
  await screen.findByText("2")
})
