-- ============================================================================
-- 24_seed_hot_feeds.sql · 发现页「热门 / 关注」动态增量数据
-- ----------------------------------------------------------------------------
-- 用途：为 Flutter 发现 Tab（flutter_planstar_app/lib/features/discover/
--       discover_page.dart）补充 8 条社区动态，覆盖：
--       - GET /v4/feed/hot  （按 likes、views 降序）
--       - GET /v1/feed      （按 gmt_create 降序）
--       - GET /v1/tweets/{id}
--       - 动态视频角标（feed_media 中 media_type='video' → hasVideo=true）
-- 关联：动态 activity.activityId 指向 23_seed_projects.sql 的企划 9001~9004，
--       卡片海报/标题可回落到对应企划。
-- 视频：B 站跳转链接统一使用占位地址
--       https://www.bilibili.com/video/BV1AM4y1M71p/
-- 幂等：feed 依赖 uk_feed_feed_id、feed_media 依赖主键 id，均使用 INSERT IGNORE，
--       可重复执行、不会重复插入。
-- 执行：服务器上经 docker exec 手工执行（数据卷非空时 initdb 不会自动跑本文件）：
--   cd /opt/planstar/planstar_backend
--   export C="docker compose --env-file .env.prod -f docker-compose.yml -f docker-compose.prod.yml -f docker-compose.server.yml"
--   $C exec -T mysql mysql -uroot -p'<MYSQL_ROOT_PASSWORD>' < ./sql/24_seed_hot_feeds.sql
--
-- 说明：tags 必须是对象数组 [{"name":"..."}]（data/feed.go 只解析 name 字段）；
--       activity 只读取 activityId / name；images 暂为 []，卡片海报使用标题生成。
-- ============================================================================

SET NAMES utf8mb4;

USE `planstar_community`;

-- ---------------------------------------------------------------------------
-- 一、热门动态（8 条；feed_id 9601~9608）
--     likes / views 决定 /v4/feed/hot 排序，gmt_create 决定 /v1/feed 顺序
-- ---------------------------------------------------------------------------
INSERT IGNORE INTO `feed`
  (`feed_id`, `type`, `user_id`, `user`, `content`, `title`, `name`, `poster`, `price`, `amount`,
   `is_liked`, `likes`, `reply_count`, `shares`, `views`, `click_num`, `rank_weight`, `is_quality`,
   `status`, `feed_num`, `want_watch_num`, `images`, `videos`, `tags`, `topic_list`, `activity`,
   `gmt_create`, `gmt_modified`) VALUES
  (9601, 1, 1, '{"userId":1,"userName":"企划星 PlanStar 团队"}',
   '后端、Web、Admin 的企划发布与审核链路已经跑通，App 与桌面端排在下一阶段。',
   '五端产品矩阵进入联调，Web 与 Admin 先行', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 1280, 0, 210, 28600, 14300, 980, 1, 1, 0, 0, '[]', '[]',
   '[{"name":"平台动态"}]', '[]',
   '{"activityId":9001,"name":"企划星 PlanStar · 一站式创意众筹平台"}',
   '2026-11-20 10:30:00', '2026-11-20 10:30:00'),

  (9602, 1, 2, '{"userId":2,"userName":"企划星 PlanStar 团队"}',
   '前两周只做基础动作与呼吸节奏，RPE 控制在 5-6，动作稳定后再进入强化期。',
   '零基础先练动作模式，别急着加重量', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 964, 0, 160, 21400, 10700, 960, 1, 1, 0, 0, '[]', '[]',
   '[{"name":"训练日常"}]', '[]',
   '{"activityId":9002,"name":"打造薄肌男孩 · 科学增肌塑形训练体系"}',
   '2026-11-19 18:20:00', '2026-11-19 18:20:00'),

  (9603, 1, 3, '{"userId":3,"userName":"企划星 PlanStar 团队"}',
   '选题库按人群、场景、痛点三列拆，先判断能不能持续做十期，再决定要不要拍摄。',
   '一条片子的选题会，我们是怎么开的', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 872, 0, 140, 19800, 9900, 940, 1, 1, 0, 0, '[]', '[]',
   '[{"name":"自媒体创作"}]', '[]',
   '{"activityId":9003,"name":"运营企划星球 · 自媒体内容创作实战课"}',
   '2026-11-19 12:10:00', '2026-11-19 12:10:00'),

  (9604, 1, 4, '{"userId":4,"userName":"企划星 PlanStar 团队"}',
   '大纲搭到第二卷再动笔，人物卡写清动机与弱点，存稿三章就能稳定日更。',
   '开书前先写三章存稿，日更才不慌', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 731, 0, 120, 16300, 8150, 920, 0, 1, 0, 0, '[]', '[]',
   '[{"name":"网文写作"}]', '[]',
   '{"activityId":9004,"name":"成为小说作家 · 从零到签约的网文创作课"}',
   '2026-11-18 20:40:00', '2026-11-18 20:40:00'),

  (9605, 1, 1, '{"userId":1,"userName":"企划星 PlanStar 团队"}',
   '早期共建者的致谢名单已经进入排版，官网会单独开一页展示，感谢每一位支持者。',
   '共建者墙第一批名单已整理', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 615, 0, 95, 14200, 7100, 900, 1, 1, 0, 0, '[]', '[]',
   '[{"name":"平台动态"}]', '[]',
   '{"activityId":9001,"name":"企划星 PlanStar · 一站式创意众筹平台"}',
   '2026-11-18 11:05:00', '2026-11-18 11:05:00'),

  (9606, 1, 2, '{"userId":2,"userName":"企划星 PlanStar 团队"}',
   '按体重算总量再拆到三餐，训练后一餐补足 30-40g，比集中在晚上更稳定。',
   '训练日蛋白 1.6-2.0g/kg 怎么吃', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 508, 0, 78, 11800, 5900, 880, 0, 1, 0, 0, '[]', '[]',
   '[{"name":"训练日常"}]', '[]',
   '{"activityId":9002,"name":"打造薄肌男孩 · 科学增肌塑形训练体系"}',
   '2026-11-17 19:30:00', '2026-11-17 19:30:00'),

  (9607, 1, 3, '{"userId":3,"userName":"企划星 PlanStar 团队"}',
   '主灯放在 45 度侧前方，背景留一点层次光，手机拍摄也能有干净的画面。',
   '低成本布光：一盏主灯也能出片', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 420, 0, 66, 9600, 4800, 860, 0, 1, 0, 0, '[]', '[]',
   '[{"name":"自媒体创作"}]', '[]',
   '{"activityId":9003,"name":"运营企划星球 · 自媒体内容创作实战课"}',
   '2026-11-17 10:15:00', '2026-11-17 10:15:00'),

  (9608, 1, 4, '{"userId":4,"userName":"企划星 PlanStar 团队"}',
   '平台看重稳定更新，先按自己能承受的日更字数定计划，再谈签约与收益。',
   '签约前先想清楚更新节奏', '企划星 PlanStar 团队', NULL, 0.00, 0,
   0, 356, 0, 52, 8200, 4100, 840, 0, 1, 0, 0, '[]', '[]',
   '[{"name":"网文写作"}]', '[]',
   '{"activityId":9004,"name":"成为小说作家 · 从零到签约的网文创作课"}',
   '2026-11-16 21:00:00', '2026-11-16 21:00:00');

-- ---------------------------------------------------------------------------
-- 二、动态视频（4 条；对应 feed 9601 / 9603 / 9605 / 9607）
--     media_type='video' 会让 feedBase 的 has_video 为真，卡片显示播放角标；
--     url 暂统一使用占位 B 站链接，后续替换为各条真实视频。
-- ---------------------------------------------------------------------------
INSERT IGNORE INTO `feed_media`
  (`id`, `feed_id`, `media_type`, `format`, `thumbnail`, `url`, `title`, `poster`,
   `duration`, `height`, `width`, `gmt_create`, `gmt_modified`) VALUES
  (9701, 9601, 'video', 'mp4', NULL, 'https://www.bilibili.com/video/BV1AM4y1M71p/',
   '五端产品矩阵进入联调，Web 与 Admin 先行', NULL, '12:36', 1080, 1920,
   '2026-11-20 10:30:00', '2026-11-20 10:30:00'),
  (9702, 9603, 'video', 'mp4', NULL, 'https://www.bilibili.com/video/BV1AM4y1M71p/',
   '一条片子的选题会，我们是怎么开的', NULL, '09:48', 1080, 1920,
   '2026-11-19 12:10:00', '2026-11-19 12:10:00'),
  (9703, 9605, 'video', 'mp4', NULL, 'https://www.bilibili.com/video/BV1AM4y1M71p/',
   '共建者墙第一批名单已整理', NULL, '05:12', 1080, 1920,
   '2026-11-18 11:05:00', '2026-11-18 11:05:00'),
  (9704, 9607, 'video', 'mp4', NULL, 'https://www.bilibili.com/video/BV1AM4y1M71p/',
   '低成本布光：一盏主灯也能出片', NULL, '07:25', 1080, 1920,
   '2026-11-17 10:15:00', '2026-11-17 10:15:00');

-- ---------------------------------------------------------------------------
-- 三、执行后自检（可选）
-- ---------------------------------------------------------------------------
-- 热门流（likes/views 降序）：
--   SELECT feed_id, title, likes, views,
--          EXISTS(SELECT 1 FROM feed_media m WHERE m.feed_id = f.feed_id AND m.media_type='video') AS has_video
--     FROM feed f WHERE f.feed_id BETWEEN 9601 AND 9608
--     ORDER BY likes DESC, views DESC, feed_id DESC;
-- 关联企划（应命中 9001~9004）：
--   SELECT feed_id, activity->>'$.activityId' AS activity_id FROM feed
--    WHERE feed_id BETWEEN 9601 AND 9608;
-- 视频链接：
--   SELECT feed_id, media_type, url FROM feed_media WHERE id BETWEEN 9701 AND 9704;
