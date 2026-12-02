import { dlopen, FFIType, ptr } from "bun:ffi";

const library = dlopen("libc.so.6", {
  umask: { args: [FFIType.u32], returns: FFIType.u32 },
  mq_open: { args: [FFIType.ptr, FFIType.i32, FFIType.u32, FFIType.ptr], returns: FFIType.i32 },
  mq_send: { args: [FFIType.i32, FFIType.ptr, FFIType.u64, FFIType.u32], returns: FFIType.i32 },
  mq_receive: { args: [FFIType.i32, FFIType.ptr, FFIType.u64, FFIType.ptr], returns: FFIType.i64 },
  mq_close: { args: [FFIType.i32], returns: FFIType.i32 },
});
const [operation, queue] = process.argv.slice(2);
const queuePath = Buffer.from(`${queue}\0`);

if (operation === "create") {
  library.symbols.umask(0);
  const descriptor = library.symbols.mq_open(ptr(queuePath), 64 | 2, 0o666, 0);
  console.error(`mq_open=${descriptor}`);
  if (descriptor < 0) process.exit(1);
  const payload = new TextEncoder().encode("engine-a-secret");
  const sent = library.symbols.mq_send(descriptor, ptr(payload), payload.byteLength, 0);
  console.error(`mq_send=${sent}`);
  library.symbols.mq_close(descriptor);
  process.exit(sent === 0 ? 0 : 1);
}

if (operation === "receive") {
  const descriptor = library.symbols.mq_open(ptr(queuePath), 0, 0, 0);
  console.error(`mq_open_read=${descriptor}`);
  if (descriptor < 0) process.exit(1);
  const payload = new Uint8Array(8192);
  const priority = new Uint32Array(1);
  const received = library.symbols.mq_receive(descriptor, ptr(payload), payload.byteLength, ptr(priority));
  console.error(`mq_receive=${received}`);
  library.symbols.mq_close(descriptor);
  if (received < 0) process.exit(1);
  process.stdout.write(new TextDecoder().decode(payload.subarray(0, Number(received))));
  process.exit(0);
}

process.exit(2);
