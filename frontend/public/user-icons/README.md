# 账号头像图标

来源：dashboard-icons（homarr-labs/dashboard-icons），取用其中的技术与服务图标，
仅作为 Axivow 控制台账号的装饰性头像。

- 图标按账号 id 通过 `src/components/AccessControl/userIcon.ts` 稳定映射，每个账号固定一个。
- 新增图标时把 SVG 放入本目录，并同步更新 `USER_ICONS` 列表。
- 品牌图标版权归各自项目所有；这里仅用于内部控制台的身份装饰，不使用其名称暗示关联或背书。
