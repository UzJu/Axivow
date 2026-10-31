import { ProCard } from '@ant-design/pro-components';
import { useLocation } from '@umijs/max';
import { Alert, Tabs, Typography } from 'antd';
import AssessmentsPage from '../assessments';
import FindingsPage from '../findings';

/**
 * 安全检测：Skill 检测 / MCP 检测共用评估任务与风险发现（同一 AssessmentRun/Finding
 * 模型），按入口声明目标对象；类型筛选与 MCP 专用检测器仍需后端契约，页面内如实说明。
 */
export default function DetectionPage() {
  const { pathname } = useLocation();
  const isMCP = pathname.startsWith('/detection/mcp');
  const title = isMCP ? 'MCP 检测' : 'Skill 检测';

  return (
    <ProCard
      variant="outlined"
      title={
        <Typography.Text strong style={{ fontSize: 16 }}>
          {title}
        </Typography.Text>
      }
      subTitle={`固定 ${isMCP ? 'Server 配置版本与工具证据' : 'asset_version / 内容 hash'} 后创建评估，报告、风险发现与处置在同一入口完成`}
    >
      <Alert
        type="info"
        showIcon
        style={{ marginBottom: 16 }}
        title="检测前置条件与结果边界"
        description={
          isMCP
            ? 'MCP 检测针对 Server 的命令/URL、传输方式、声明权限与工具描述；缺少工具清单或可用检测器时标记“未检查”，不推断数量，也不把完成状态当作安全通过。'
            : 'Skill 检测基于完整内容归档与固定 hash；内容缺失、超限或已过期时说明原因，不拿不完整包当完整扫描，零发现也不等于安全通过。'
        }
      />
      <Typography.Paragraph type="secondary" style={{ marginBottom: 12 }}>
        当前两个入口展示组织内全部评估任务与风险发现；按对象类型筛选与 MCP
        专用检测器待后端契约补齐，不会用前端过滤冒充完整目录。
      </Typography.Paragraph>
      <Tabs
        items={[
          { key: 'runs', label: '检测任务', children: <AssessmentsPage /> },
          { key: 'findings', label: '风险发现', children: <FindingsPage /> },
        ]}
      />
    </ProCard>
  );
}
