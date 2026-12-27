import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:multi_share_gui/crypto/envelope_v1.dart';

void main() {
  test('Dart 端 KDF 与 EnvelopeV1 与 Go 端固化向量逐字节一致', () async {
    final file = File('../pkg/protocol/testdata/crypto_vectors.json');
    expect(file.existsSync(), isTrue, reason: '缺少 Go 端固化的互通测试向量文件');

    final v = jsonDecode(await file.readAsString()) as Map<String, dynamic>;
    final origin = v['canonical_server_origin'] as String;
    final domain = v['domain_name'] as String;
    final password = v['domain_password'] as String;
    final shareId = v['share_id'] as String;

    // 1. 验证 CanonicalServerOrigin
    expect(canonicalServerOrigin('HTTPS://Share.Example.COM:443/abc'), origin);

    // 2. 验证 Argon2id + HKDF 双密钥派生与 Go 完全一致
    final keys = await deriveDomainKeys(origin, domain, password);
    expect(keys, isNotNull);
    expect(b64UrlEncode(keys!.authKey), v['expected_domain_auth_key']);
    expect(b64UrlEncode(keys.e2eeKey), v['expected_domain_e2ee_key']);

    // 3. 验证 keywrap
    final contentKey = b64UrlDecode(v['content_key_b64'] as String);
    final kwNonce = b64UrlDecode(v['keywrap_nonce_b64'] as String);
    final wrapped = await wrapDomainKey(
      domainE2eeKey: keys.e2eeKey,
      contentKey: contentKey,
      nonce: kwNonce,
      shareId: shareId,
      domainName: domain,
    );
    expect(wrapped, v['expected_wrapped_key_b64']);

    final unwrapped = await unwrapDomainKey(
      domainE2eeKey: keys.e2eeKey,
      wrappedB64: wrapped,
      shareId: shareId,
      domainName: domain,
    );
    expect(unwrapped, contentKey);

    // 4. 验证 manifest 解密
    final manifestMap = await decryptManifest(
      contentKey: contentKey,
      shareId: shareId,
      encB64: v['expected_manifest_env_b64'] as String,
    );
    expect(manifestMap['title'], (v['manifest_plain'] as Map<String, dynamic>)['title']);

    // 5. 验证 text 解密
    final textEnv = b64UrlDecode(v['expected_text_env_b64'] as String);
    final textMime = v['text_mime'] as String;
    final plainText = await openEnvelopeV1(
      key: contentKey,
      envelope: textEnv,
      aad: aadText(shareId, textMime),
    );
    expect(utf8.decode(plainText), v['text_plain']);

    // 6. 验证 chunk 解密
    final streamPrefix = b64UrlDecode(v['stream_prefix_b64'] as String);
    final chunkEnv = b64UrlDecode(v['expected_chunk_env_b64'] as String);
    final plainChunk = await decryptChunk(
      contentKey: contentKey,
      streamPrefix: streamPrefix,
      shareId: shareId,
      fileIndex: (v['chunk_file_index'] as num).toInt(),
      chunkIndex: (v['chunk_index'] as num).toInt(),
      isFinal: v['chunk_is_final'] as bool,
      envelope: chunkEnv,
    );
    expect(utf8.decode(plainChunk), v['chunk_plain']);

    // 7. 篡改 AAD 负例必须失败
    expect(
      () => unwrapDomainKey(
        domainE2eeKey: keys.e2eeKey,
        wrappedB64: wrapped,
        shareId: shareId,
        domainName: 'tampered-domain',
      ),
      throwsA(anything),
    );
    expect(
      () => decryptChunk(
        contentKey: contentKey,
        streamPrefix: streamPrefix,
        shareId: shareId,
        fileIndex: (v['chunk_file_index'] as num).toInt(),
        chunkIndex: (v['chunk_index'] as num).toInt(),
        isFinal: !(v['chunk_is_final'] as bool),
        envelope: chunkEnv,
      ),
      throwsA(anything),
    );
  });
}
