import { closeSync, openSync, writeSync } from "node:fs";

const fifoPath = process.argv[2];
if (fifoPath === undefined) throw new Error("FIFO path is required");

const fifo = openSync(fifoPath, "w");
process.stdout.write("READY\n");
let release = "";
for await (const chunk of process.stdin) release += Buffer.from(chunk).toString("utf8");
writeSync(fifo, release);
closeSync(fifo);
