-- Keys referenced by the CNNC ERP configuration artifact (application-global / application-secret 1.5.1.B327) that no other
-- seed, resource binding or runtime input supplies. Sensitive keys never carry a default; values belong to each environment.
INSERT INTO common_render_keys (key_name,category,level,value_type,default_value,output_file,target_path,label,seed_group,preset_value,sensitive) VALUES
  ('SERVICE_AUTHORIZATION_URL', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'SERVICE_AUTHORIZATION_URL', '认证服务地址（service_authorization_url）', '认证', 'https://example.com/path', FALSE),
  ('STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'STARLING_PROCESS_ENGINE_AUTH_TOKENTYPE', '灵雀流程引擎认证方式（starling.process.engine.auth.tokenType）', '灵雀运行时', 'Authentication', FALSE),
  ('FDN_WRITE_RENTER_ID_LIST', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'FDN_WRITE_RENTER_ID_LIST', 'FDN Redis 写入租户列表（meta.fdn.redis.writeRenterIdList）', 'FDN', NULL, FALSE),
  ('META_ENCRYPTION_PROFILE', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'META_ENCRYPTION_PROFILE', '元数据加密配置档（meta.encryption.profile）', 'kms', NULL, FALSE),
  ('SENSITIVE_ENCRYPT', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'SENSITIVE_ENCRYPT', '敏感字段加密开关（meta.sensitive.encrypt.enabled）', '安全', NULL, FALSE),
  ('JWT_PRIVATEKEY', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'JWT_PRIVATEKEY', 'JWT 私钥（security.group.privatekey）', 'jwt', NULL, TRUE),
  ('JWT_PUBLICKEY', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'JWT_PUBLICKEY', 'JWT 公钥（security.gateway.publickey、security.group.publickey）', 'jwt', NULL, TRUE),
  ('JWT_SIGNKEY', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'JWT_SIGNKEY', 'JWT 签名密钥（meta.jwt.signKey）', 'jwt', NULL, TRUE),
  ('META_ENCRYPTION_ACCESSKEY', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'META_ENCRYPTION_ACCESSKEY', 'KMS 加密访问密钥 AK（meta.encryption.accessKey）', 'kms', NULL, TRUE),
  ('META_ENCRYPTION_SECRETKEY', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'META_ENCRYPTION_SECRETKEY', 'KMS 加密访问密钥 SK（meta.encryption.secretKey）', 'kms', NULL, TRUE),
  ('META_ENCRYPTION_KEYID', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'META_ENCRYPTION_KEYID', 'KMS 加密密钥 ID（meta.encryption.keyId）', 'kms', NULL, TRUE),
  ('SERVER_SSL_KEYSTORE_PWD', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'SERVER_SSL_KEYSTORE_PWD', 'HTTPS 全链路证书口令（server.ssl.key-store-password、server.ssl.key-password）', 'https全链路', NULL, TRUE),
  ('TEMP_META_FDN_REDIS_PASSWD', 'runtime', 'default', 'string', NULL, 'application-secret.properties', 'TEMP_META_FDN_REDIS_PASSWD', 'FDN Redis 口令（meta.fdn.redis.password）', 'FDN', NULL, TRUE),
  ('GUOMI_HMAC_KEY', 'runtime', 'default', 'string', NULL, 'application-global.properties', 'GUOMI_HMAC_KEY', '国密 HMAC 密钥（guomi.hmac.key）', '国密', NULL, TRUE)
