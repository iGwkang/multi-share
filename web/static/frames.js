/* multi-share 浏览器二进制帧编解码与严格串行异步帧队列（兼容浏览器 <script> 与 Node 测试） */
((global) => {
  const FRAME_MAGIC_0 = 0x4d;
  const FRAME_MAGIC_1 = 0x53;
  const FRAME_VERSION = 0x01;
  const FRAME_HEADER_LEN = 28;

  const MSG_META_REQ = 0x01;
  const MSG_META_RESP = 0x02;
  const MSG_CHUNK_REQ = 0x03;
  const MSG_CHUNK_DATA = 0x04;
  const MSG_CHUNK_ACK = 0x05;
  const MSG_ZIP_STREAM_REQ = 0x06;
  const MSG_TRANSFER_DONE = 0x07;
  const MSG_TRANSFER_ERR = 0x08;

  function encodeFrame(msgType, streamID, fileIndex, chunkIndex, offset, payloadBytes) {
    const payload = payloadBytes || new Uint8Array(0);
    const out = new Uint8Array(FRAME_HEADER_LEN + payload.length);
    out[0] = FRAME_MAGIC_0;
    out[1] = FRAME_MAGIC_1;
    out[2] = FRAME_VERSION;
    out[3] = msgType;
    const dv = new DataView(out.buffer);
    dv.setUint32(4, streamID >>> 0, false);
    dv.setUint32(8, fileIndex >>> 0, false);
    dv.setUint32(12, chunkIndex >>> 0, false);
    dv.setBigUint64(16, BigInt(offset), false);
    dv.setUint32(24, payload.length >>> 0, false);
    out.set(payload, FRAME_HEADER_LEN);
    return out;
  }

  function decodeFrame(buf) {
    const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf);
    if (bytes.length < FRAME_HEADER_LEN || bytes[0] !== FRAME_MAGIC_0 || bytes[1] !== FRAME_MAGIC_1) {
      throw new Error('数据帧头校验失败');
    }
    const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
    const plen = dv.getUint32(24, false);
    if (bytes.length < FRAME_HEADER_LEN + plen) {
      throw new Error('数据帧载荷长度不足');
    }
    return {
      msgType: bytes[3],
      streamID: dv.getUint32(4, false),
      fileIndex: dv.getUint32(8, false),
      chunkIndex: dv.getUint32(12, false),
      offset: Number(dv.getBigUint64(16, false)),
      payload: bytes.slice(FRAME_HEADER_LEN, FRAME_HEADER_LEN + plen),
    };
  }

  // 创建严格 FIFO 串行异步任务队列，避免多片 E2EE 解密与磁盘流式写入乱序竞态
  function createSerialQueue(onError) {
    let tail = Promise.resolve();
    let failed = false;
    return {
      enqueue(taskFn) {
        tail = tail.then(async () => {
          if (failed) return;
          await taskFn();
        }).catch(async (err) => {
          if (failed) return;
          failed = true;
          if (onError) await onError(err);
        });
        return tail;
      },
      drain() {
        return tail;
      },
    };
  }

  global.MShareFrames = {
    FRAME_HEADER_LEN,
    MSG_META_REQ,
    MSG_META_RESP,
    MSG_CHUNK_REQ,
    MSG_CHUNK_DATA,
    MSG_CHUNK_ACK,
    MSG_ZIP_STREAM_REQ,
    MSG_TRANSFER_DONE,
    MSG_TRANSFER_ERR,
    encodeFrame,
    decodeFrame,
    createSerialQueue,
  };
})(globalThis);
