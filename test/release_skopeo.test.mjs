import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";

const root = fileURLToPath(new URL("../", import.meta.url));
const release = Bun.YAML.parse(readFileSync(path.join(root, ".github/workflows/release.yaml"), "utf8"));

test("image publication runs the validated archive script in the Skopeo container", () => {
  const job = release.jobs["image-publish"];
  const publish = job.steps.find((step) => step.name === "Publish the validated OCI archive without rebuilding");

  expect(publish.env).toEqual({
    GHCR_TOKEN: "${{ secrets.GITHUB_TOKEN }}",
    GHCR_USER: "${{ github.actor }}",
    GITHUB_REPOSITORY: "${{ github.repository }}",
    TAG: "${{ github.ref_name }}",
  });
  expect(publish.run).toContain("--volume \"$GITHUB_WORKSPACE:$GITHUB_WORKSPACE\"");
  expect(publish.run).toContain("--entrypoint bash");
  expect(publish.run).toContain("quay.io/skopeo/stable:latest");
  expect(publish.run).toContain("$GITHUB_WORKSPACE/scripts/publish-oci-to-ghcr.sh");
  expect(publish.run).not.toMatch(/\bsudo\b/);
});
