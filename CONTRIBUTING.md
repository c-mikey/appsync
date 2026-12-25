# 贡献指南

感谢你对本项目的关注与支持！

## 开发前原则

1. **所有项目文件均置于仓库根目录内**，不在仓库外生成配置或依赖路径。
2. **保护用户隐私**：不要在 Issue、PR 或测试样例中提交包含个人用户名、私人路径、Token 或真实私密软件清单的数据。
3. **验证优先**：新识别策略（如新的二进制元数据提取器或安装源识别规则）应先在 `spikes/` 下提供只读验证脚本与实测覆盖率数据。
4. **安全第一**：任何涉及自动下载、校验和执行外部安装程序的功能，必须遵循 [SECURITY.md](./SECURITY.md) 中的人工确认与校验护栏。

## 提交流程

1. Fork 本仓库并从 `main` 创建特性分支（如 `feat/zone-id-probe`、`docs/update-roadmap`）。
2. 遵循清晰的提交信息规范（推荐使用 Conventional Commits：`feat:`、`fix:`、`docs:`、`chore:`、`test:`）。
3. 重要架构或产品决策请同步沉淀到 `obsidian/05-决策日志/`。
4. 发起 Pull Request，说明改动背景、验证方式与影响范围。

## 发布前同步首页

1. 对照实际操作更新中英文 README。配对、安装、更新或卸载行为变化时，同时核对架构、设计、路线图、安全说明和发布页使用说明。将本次变化写入 `CHANGELOG.md`，标题格式为 `## [版本号] - YYYY-MM-DD`，版本号不带 v。
2. 首页版本徽章读取 GitHub 正式发布记录，下载链接始终指向 `releases/latest`。不要将 AppSync 版本号写进截图或首页正文。
3. 两个主视图有改动时，在 `src/frontend` 执行 `npm ci` 和 `npm run docs:render`。使用 Windows 上的 Chrome 或 Edge（可设 `CHROME_PATH`），脚本用示例数据渲染实际前端，临时文件位于仓库内的 `.toolchain/docs-render`。检查选中数量、更新提示、截断和隐私，再一起提交 `docs/assets` 下的两张图和校验文件。
4. 执行 `npm run docs:check`。CI 和发布流程都会检查截图、相关代码指纹和双语首页链接，打标签时还检查对应的变更记录。文案是否符合实际功能仍需人工核对。
