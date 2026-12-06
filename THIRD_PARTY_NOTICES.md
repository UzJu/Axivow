# 第三方声明（Third-Party Notices）

本仓库以 [MIT](LICENSE) 发布，Copyright (c) 2026 Axivow。以下组件为第三方来源或适用不同许可证，**不属于上述 MIT 授权范围**。

## 例外组件

### React Bits GridScan

- 路径：`frontend/src/components/GridScan/`
- 来源：<https://www.reactbits.dev/backgrounds/grid-scan>，源码仓库 <https://github.com/DavidHDev/react-bits>
- 许可证：**MIT + Commons Clause License Condition v1.0**（非 OSI 开源许可）
- 版权行：Copyright (c) 2026 David Haz
- 限制：不得单独出售、再许可或再分发组件本身（包括单独、打包或作为移植版本），仅可作为应用、网站或产品的一部分使用。
- 完整许可证文本与说明见 [`frontend/THIRD_PARTY_NOTICES.md`](frontend/THIRD_PARTY_NOTICES.md) 第 3 节。

## 脚手架与文档来源

- Console 初始脚手架来自 [Ant Design Pro](https://github.com/ant-design/ant-design-pro)（MIT，Copyright (c) 2019-present Alipay.inc）。其许可证留存于 `frontend/LICENSE`，归属说明见 `frontend/CLAUDE.md` 与 `frontend/THIRD_PARTY_NOTICES.md`。
- `frontend/CLAUDE.md` 的「General Coding Discipline」一节改编自 Karpathy Guidelines（MIT），来源与许可说明见 `frontend/THIRD_PARTY_NOTICES.md`。

## 依赖许可证

Go 与 npm 第三方依赖各自保留其原始许可证（MIT / BSD / Apache-2.0 / ISC 等）。分发 Docker 镜像或二进制安装包时，需随附对应的版权与许可声明；Apache-2.0 依赖的 NOTICE 义务必须在发布制品中满足。发布流水线应生成并附带完整的第三方许可证清单与 SBOM（见 `docs/architecture/deployment.md` 发布前事项）。

## 声明维护

- 新增或替换带第三方来源的代码、字体、图标、图片或文档素材时，必须同步更新本文件与 `frontend/THIRD_PARTY_NOTICES.md`。
- 本文件不构成法律意见；公开发布前如涉及许可证解释，请由法务确认。
