import { App, Alert, Form, Input, Modal } from 'antd';
import { useState } from 'react';
import type { SkillTask } from '@/services/axivow/assessments';
import { disposeSkill } from '@/services/axivow/assessments';
import { shortPath } from './presentation';
import styles from './style.module.less';

const { TextArea } = Input;

export default function RestoreModal({
  open,
  task,
  quarantineActionID,
  onClose,
  onDone,
}: {
  open: boolean;
  task: SkillTask;
  quarantineActionID: string;
  onClose: () => void;
  onDone: () => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<{ reason: string }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async () => {
    let values: { reason: string };
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await disposeSkill({
        endpoint_id: task.endpoint_id,
        action: 'restore',
        quarantine_command_id: quarantineActionID,
        reason: values.reason.trim(),
      });
      message.success(
        `恢复请求已提交（${result.id.slice(0, 8)}），等待终端确认执行结果`,
      );
      onDone();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : '恢复请求提交失败，请重试');
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      title="恢复 Skill"
      onCancel={() => !busy && onClose()}
      onOk={submit}
      okText="确认恢复"
      cancelText="取消"
      okButtonProps={{ loading: busy }}
      width={520}
      destroyOnHidden
    >
      {error && (
        <Alert
          type="error"
          showIcon
          title={error}
          style={{ marginBottom: 16 }}
        />
      )}
      <p className={styles.dispositionLead}>
        将把 <strong>{task.endpoint_hostname || '未知终端'}</strong> 上的{' '}
        <code>SKILL.md</code> 改回，并在下次扫描时重新纳入发现；脚本等文件在隔离期间未被改动。
      </p>
      <dl className={styles.dispositionInfo}>
        <div>
          <dt>终端</dt>
          <dd>
            {task.endpoint_hostname || '未知终端'}
            {task.endpoint_os ? ` · ${task.endpoint_os}` : ''}
          </dd>
        </div>
        <div>
          <dt>Skill 路径</dt>
          <dd>
            <code title={task.source_path}>{shortPath(task.source_path)}</code>
          </dd>
        </div>
        <div>
          <dt>隔离动作</dt>
          <dd>
            <code>{quarantineActionID.slice(0, 8)}</code>
          </dd>
        </div>
      </dl>
      <Form form={form} layout="vertical">
        <Form.Item
          name="reason"
          label="恢复原因"
          rules={[
            { required: true, message: '请填写恢复原因' },
            { min: 4, message: '至少填写 4 个字符' },
          ]}
        >
          <TextArea
            rows={3}
            maxLength={500}
            showCount
            placeholder="例如：人工复核后确认该 Skill 可恢复使用"
          />
        </Form.Item>
      </Form>
    </Modal>
  );
}
