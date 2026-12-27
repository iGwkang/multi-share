import 'dart:convert';
import 'dart:typed_data';

import 'package:cryptography/cryptography.dart';

/// EnvelopeV1 字节格式：version(1B=0x01) || nonce(12B) || ciphertext(N) || tag(16B)
const int envelopeV1Version = 0x01;
const int envelopeV1NonceLen = 12;
const int envelopeV1TagLen = 16;

/// 无填充 Base64URL 解码（RFC 4648 RawURLEncoding）
Uint8List b64UrlDecode(String s) {
  final pad = (4 - s.length % 4) % 4;
  return Uint8List.fromList(base64Url.decode(s + ('=' * pad)));
}

/// 无填充 Base64URL 编码
String b64UrlEncode(List<int> bytes) => base64Url.encode(bytes).replaceAll('=', '');

/// 规范化服务端 Origin（与 Go 端 crypto.CanonicalServerOrigin 完全一致）
String canonicalServerOrigin(String rawUrl) {
  final uri = Uri.parse(rawUrl.trim());
  if (uri.scheme.isEmpty || uri.host.isEmpty) {
    throw FormatException('无效的服务端 URL: $rawUrl');
  }
  var scheme = uri.scheme.toLowerCase();
  if (scheme == 'ws') {
    scheme = 'http';
  } else if (scheme == 'wss') {
    scheme = 'https';
  }
  var host = uri.host.toLowerCase();
  if (host.contains(':') && !host.startsWith('[')) {
    host = '[$host]';
  }
  final hasPort = uri.hasPort;
  final port = uri.port;
  if (!hasPort || (scheme == 'http' && port == 80) || (scheme == 'https' && port == 443)) {
    return '$scheme://$host';
  }
  return '$scheme://$host:$port';
}

/// 从域密码、规范化 Origin 与域名派生 domain_auth_key 与 domain_e2ee_key
class DomainKeys {
  final Uint8List authKey;
  final Uint8List e2eeKey;
  const DomainKeys({required this.authKey, required this.e2eeKey});
}

Future<DomainKeys?> deriveDomainKeys(
  String canonicalOrigin,
  String domainName,
  String password,
) async {
  if (password.isEmpty) return null;
  final salt = utf8.encode('multi-share:domain:v1:$canonicalOrigin|$domainName');
  final argon2 = Argon2id(
    parallelism: 4,
    memory: 65536,
    iterations: 2,
    hashLength: 32,
  );
  final master = await argon2.deriveKey(
    secretKey: SecretKey(utf8.encode(password)),
    nonce: salt,
  );
  final hkdf = Hkdf(hmac: Hmac.sha256(), outputLength: 32);
  final authKey = await hkdf.deriveKey(
    secretKey: master,
    nonce: const [],
    info: utf8.encode('multi-share:auth:v1'),
  );
  final e2eeKey = await hkdf.deriveKey(
    secretKey: master,
    nonce: const [],
    info: utf8.encode('multi-share:e2ee:v1'),
  );
  return DomainKeys(
    authKey: Uint8List.fromList(await authKey.extractBytes()),
    e2eeKey: Uint8List.fromList(await e2eeKey.extractBytes()),
  );
}

Uint8List _be32(int v) {
  final b = ByteData(4)..setUint32(0, v, Endian.big);
  return b.buffer.asUint8List();
}

Uint8List aadKeyWrap(String shareId, String domainName) =>
    Uint8List.fromList(utf8.encode('mshare-v1|keywrap|$shareId|$domainName'));

Uint8List aadManifest(String shareId) =>
    Uint8List.fromList(utf8.encode('mshare-v1|manifest|$shareId'));

Uint8List aadText(String shareId, String mimeType) =>
    Uint8List.fromList(utf8.encode('mshare-v1|text|$shareId|$mimeType'));

Uint8List aadChunk(String shareId, int fileIndex, int chunkIndex, bool isFinal) {
  final prefix = utf8.encode('mshare-v1|chunk|$shareId|');
  final out = BytesBuilder(copy: false)
    ..add(prefix)
    ..add(_be32(fileIndex))
    ..addByte(0x7c)
    ..add(_be32(chunkIndex))
    ..addByte(0x7c)
    ..addByte(isFinal ? 1 : 0);
  return out.toBytes();
}

Uint8List chunkNonce(List<int> streamPrefix, int chunkIndex) {
  if (streamPrefix.length != 8) {
    throw ArgumentError('stream_prefix 必须为 8 字节');
  }
  final out = BytesBuilder(copy: false)
    ..add(streamPrefix)
    ..add(_be32(chunkIndex));
  return out.toBytes();
}

Future<Uint8List> sealEnvelopeV1({
  required List<int> key,
  required List<int> nonce,
  required List<int> plaintext,
  required List<int> aad,
}) async {
  if (key.length != 32) throw ArgumentError('EnvelopeV1 密钥必须为 32 字节');
  if (nonce.length != envelopeV1NonceLen) throw ArgumentError('EnvelopeV1 nonce 必须为 12 字节');
  final gcm = AesGcm.with256bits();
  final box = await gcm.encrypt(
    plaintext,
    secretKey: SecretKey(key),
    nonce: nonce,
    aad: aad,
  );
  final out = BytesBuilder(copy: false)
    ..addByte(envelopeV1Version)
    ..add(nonce)
    ..add(box.cipherText)
    ..add(box.mac.bytes);
  return out.toBytes();
}

Future<Uint8List> openEnvelopeV1({
  required List<int> key,
  required List<int> envelope,
  required List<int> aad,
}) async {
  if (key.length != 32) throw ArgumentError('EnvelopeV1 密钥必须为 32 字节');
  if (envelope.length < 1 + envelopeV1NonceLen + envelopeV1TagLen) {
    throw const FormatException('EnvelopeV1 数据过短');
  }
  if (envelope[0] != envelopeV1Version) {
    throw FormatException('不支持的 Envelope 版本: ${envelope[0]}');
  }
  final nonce = envelope.sublist(1, 1 + envelopeV1NonceLen);
  final tagStart = envelope.length - envelopeV1TagLen;
  final cipherText = envelope.sublist(1 + envelopeV1NonceLen, tagStart);
  final macBytes = envelope.sublist(tagStart);
  final gcm = AesGcm.with256bits();
  final plain = await gcm.decrypt(
    SecretBox(cipherText, nonce: nonce, mac: Mac(macBytes)),
    secretKey: SecretKey(key),
    aad: aad,
  );
  return Uint8List.fromList(plain);
}

Future<String> wrapDomainKey({
  required List<int> domainE2eeKey,
  required List<int> contentKey,
  required List<int> nonce,
  required String shareId,
  required String domainName,
}) async {
  final env = await sealEnvelopeV1(
    key: domainE2eeKey,
    nonce: nonce,
    plaintext: contentKey,
    aad: aadKeyWrap(shareId, domainName),
  );
  return b64UrlEncode(env);
}

Future<Uint8List> unwrapDomainKey({
  required List<int> domainE2eeKey,
  required String wrappedB64,
  required String shareId,
  required String domainName,
}) {
  return openEnvelopeV1(
    key: domainE2eeKey,
    envelope: b64UrlDecode(wrappedB64),
    aad: aadKeyWrap(shareId, domainName),
  );
}

Future<String> encryptManifest({
  required List<int> contentKey,
  required List<int> nonce,
  required String shareId,
  required Map<String, dynamic> manifest,
}) async {
  final env = await sealEnvelopeV1(
    key: contentKey,
    nonce: nonce,
    plaintext: utf8.encode(jsonEncode(manifest)),
    aad: aadManifest(shareId),
  );
  return b64UrlEncode(env);
}

Future<Map<String, dynamic>> decryptManifest({
  required List<int> contentKey,
  required String shareId,
  required String encB64,
}) async {
  final raw = await openEnvelopeV1(
    key: contentKey,
    envelope: b64UrlDecode(encB64),
    aad: aadManifest(shareId),
  );
  return jsonDecode(utf8.decode(raw)) as Map<String, dynamic>;
}

Future<Uint8List> encryptChunk({
  required List<int> contentKey,
  required List<int> streamPrefix,
  required String shareId,
  required int fileIndex,
  required int chunkIndex,
  required bool isFinal,
  required List<int> plaintext,
}) {
  return sealEnvelopeV1(
    key: contentKey,
    nonce: chunkNonce(streamPrefix, chunkIndex),
    plaintext: plaintext,
    aad: aadChunk(shareId, fileIndex, chunkIndex, isFinal),
  );
}

Future<Uint8List> decryptChunk({
  required List<int> contentKey,
  required List<int> streamPrefix,
  required String shareId,
  required int fileIndex,
  required int chunkIndex,
  required bool isFinal,
  required List<int> envelope,
}) async {
  final expectedNonce = chunkNonce(streamPrefix, chunkIndex);
  for (var i = 0; i < envelopeV1NonceLen; i++) {
    if (envelope[1 + i] != expectedNonce[i]) {
      throw const FormatException('分片 Nonce 与预期流序号不一致');
    }
  }
  return openEnvelopeV1(
    key: contentKey,
    envelope: envelope,
    aad: aadChunk(shareId, fileIndex, chunkIndex, isFinal),
  );
}
