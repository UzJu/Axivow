import { Alert, App, Button, Flex, Input, Modal, Typography } from 'antd';
import { useState } from 'react';
import type {
  ControlActionIntent,
  UninstallReport,
} from '@/services/axivow/actions';
import {
  apiErrorMessage,
  revokeUninstallCredential,
  submitUninstallOperatorReport,
} from '@/services/axivow/actions';
import { formatAbsoluteTime } from './service';

const credentialLabel = {
  active: '有效',
  revoked: '已撤销',
  replaced: '已更换',
  unavailable: '无派发凭据快照',
};
const observationLabel: Record<string, string> = {
  absent: '未发现',
  present: '仍存在',
  running: '仍在运行',
  query_failed: '查询失败',
  unknown: '未知',
  pending_reboot: '等待重启',
};

export function UninstallObservation({
  report,
  heartbeat,
}: {
  report: UninstallReport;
  heartbeat?: string;
}) {
  const conflict =
    heartbeat && Date.parse(heartbeat) > Date.parse(report.observed_at);
  return (
    <>
      <div>人工报告 · {formatAbsoluteTime(report.observed_at)}</div>
      <div>
        服务：{observationLabel[report.service]} · 进程：
        {observationLabel[report.processes]} · 文件：
        {observationLabel[report.files]}
      </div>
      {conflict && (
        <Alert type="warning" showIcon title="该安装在人工观察后仍有心跳" />
      )}
    </>
  );
}

export default function UninstallControls({
  action,
  allowed,
  onChange,
}: {
  action: ControlActionIntent;
  allowed: boolean;
  onChange: () => void;
}) {
  const { message } = App.useApp();
  const [mode, setMode] = useState<'report' | 'revoke' | null>(null);
  const [submitting, setSubmitting] = useState(false);
  const [input, setInput] = useState('');
  const [error, setError] = useState('');
  const target = action.uninstall_target;
  if (!target) return null;
  const open = (next: 'report' | 'revoke') => {
    setMode(next);
    setError('');
  };
  async function submit() {
    if (!target || !allowed || submitting) return;
    setSubmitting(true);
    setError('');
    try {
      if (mode === 'report') {
        let report: unknown;
        try {
          report = JSON.parse(input);
        } catch {
          setError('请输入有效的报告 JSON');
          return;
        }
        await submitUninstallOperatorReport(action, report);
        setInput('');
        void message.success('已记录人工报告');
      } else {
        await revokeUninstallCredential(action, target.installation_id);
        void message.success('派发凭据已撤销');
      }
      setMode(null);
      onChange();
    } catch (err) {
      setError(apiErrorMessage(err, '提交失败'));
    } finally {
      setSubmitting(false);
    }
  }
  return (
    <section aria-label="卸载证据与凭据">
      {action.uninstall_pending_reboot && (
        <Alert type="warning" showIcon title="端点回报仍需重启，清理待核验" />
      )}
      <Typography.Paragraph>
        派发安装：{target.installation_id}
        <br />
        派发凭据：{credentialLabel[target.credential_state]}
        {target.last_heartbeat_at && (
          <>
            <br />
            该安装最后心跳：{formatAbsoluteTime(target.last_heartbeat_at)}
          </>
        )}
      </Typography.Paragraph>
      {allowed && (
        <Flex gap={8} wrap>
          <Button
            href={`data:application/json;charset=utf-8,${encodeURIComponent(JSON.stringify(target))}`}
            download="uninstall-target.json"
          >
            下载采集目标
          </Button>
          <Button onClick={() => open('report')}>提交人工报告</Button>
          {target.credential_state === 'active' && (
            <Button danger onClick={() => open('revoke')}>
              撤销派发凭据
            </Button>
          )}
        </Flex>
      )}
      <Modal
        open={Boolean(mode)}
        title={mode === 'report' ? '提交人工报告' : '撤销派发凭据'}
        okText={mode === 'report' ? '记录报告' : '确认撤销凭据'}
        cancelText="返回"
        confirmLoading={submitting}
        okButtonProps={{ danger: mode === 'revoke' }}
        onOk={() => void submit()}
        onCancel={() => {
          if (!submitting) setMode(null);
        }}
      >
        {mode === 'report' ? (
          <>
            <Typography.Paragraph>
              粘贴采集脚本输出的报告
              JSON。报告作为人工观察记录，清理状态仍按端点回报显示。
            </Typography.Paragraph>
            <Input.TextArea
              aria-label="报告 JSON"
              rows={8}
              value={input}
              onChange={(event) => setInput(event.target.value)}
            />
          </>
        ) : (
          <Typography.Paragraph>
            撤销安装 {target.installation_id}{' '}
            派发时使用的凭据。该操作会阻止凭据重新连接，清理状态独立显示。
          </Typography.Paragraph>
        )}
        {error && <Alert type="error" showIcon title={error} />}
      </Modal>
    </section>
  );
}
