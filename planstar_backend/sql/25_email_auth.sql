-- ========================================================================
--  planstar · 25_email_auth.sql
--  邮箱登录/注册支撑（腾讯云邮件推送 SES，ADR-0012）
--    1) user_info.email（登录邮箱，唯一；历史行保持 NULL，唯一索引允许多 NULL）
--    2) email_login_code（邮箱验证码，HMAC 摘要入库，10 分钟有效）
--  均可重复执行（幂等）。
-- ========================================================================

SET NAMES utf8mb4;

-- ---------------------------------------------------------------------
-- 1. user_info.email
--    历史用户没有邮箱，列必须可空；唯一索引对多个 NULL 不生效，避免
--    「大量空串邮箱」触发唯一键冲突。
-- ---------------------------------------------------------------------
SET @has_email := (
  SELECT COUNT(*) FROM information_schema.columns
   WHERE table_schema = 'planstar_user' AND table_name = 'user_info' AND column_name = 'email'
);
SET @ddl := IF(@has_email = 0,
  'ALTER TABLE `planstar_user`.`user_info` ADD COLUMN `email` VARCHAR(255) NULL DEFAULT NULL COMMENT ''登录邮箱（邮箱注册/登录）'' AFTER `mobile_no`',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

SET @has_uk := (
  SELECT COUNT(*) FROM information_schema.statistics
   WHERE table_schema = 'planstar_user' AND table_name = 'user_info' AND index_name = 'uk_user_email'
);
SET @ddl := IF(@has_uk = 0,
  'ALTER TABLE `planstar_user`.`user_info` ADD UNIQUE KEY `uk_user_email` (`email`)',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------------------------------------------------------------------
-- 1.1 mobile_no 允许 NULL
--     uk_user_info_mobile_no 是唯一索引，多个空串会互相冲突；邮箱注册用户
--     不填手机号，必须写 NULL（MySQL 唯一索引允许多个 NULL）。
-- ---------------------------------------------------------------------
SET @mobile_nullable := (
  SELECT IS_NULLABLE FROM information_schema.columns
   WHERE table_schema = 'planstar_user' AND table_name = 'user_info' AND column_name = 'mobile_no'
);
SET @ddl := IF(@mobile_nullable = 'NO',
  'ALTER TABLE `planstar_user`.`user_info` MODIFY COLUMN `mobile_no` VARCHAR(32) NULL DEFAULT NULL COMMENT ''手机号''',
  'SELECT 1');
PREPARE stmt FROM @ddl; EXECUTE stmt; DEALLOCATE PREPARE stmt;

-- ---------------------------------------------------------------------
-- 2. email_login_code
--    code 存 HMAC-SHA256 摘要（16 位 hex），不存明文；
--    attempts 记录错误尝试次数，达到上限即作废（5 次）。
-- ---------------------------------------------------------------------
CREATE TABLE IF NOT EXISTS `planstar_user`.`email_login_code` (
  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT COMMENT '主键ID',
  `email` VARCHAR(255) NOT NULL COMMENT '收件邮箱（小写归一）',
  `code` VARCHAR(32) NOT NULL COMMENT '验证码 HMAC 摘要',
  `attempts` TINYINT UNSIGNED NOT NULL DEFAULT 0 COMMENT '已尝试次数',
  `expire_time` DATETIME NOT NULL COMMENT '过期时间',
  `gmt_create` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP COMMENT '创建时间',
  `gmt_modified` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP COMMENT '更新时间',
  PRIMARY KEY (`id`),
  KEY `idx_email_login_code_email` (`email`)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci COMMENT='邮箱登录/注册验证码' ROW_FORMAT=DYNAMIC;
