import {
  ArrowLeftOutlined,
  DesktopOutlined,
  ReloadOutlined,
  SafetyCertificateOutlined,
  StopOutlined,
  UndoOutlined,
} from '@ant-design/icons';
import { Link, useAccess, useIntl, useParams } from '@umijs/max';
import { Alert, Button, Popconfirm, Skeleton, Tabs, Tag } from 'antd';
import { useState } from 'react';
import { productName } from '@/components/AIInventory/model';
import AssessmentCreateDrawer, {
  skillName,
} from '@/components/AssessmentCreateDrawer';
import SandboxEvidencePanel from '@/components/SandboxEvidence';
import Dispositions from '@/pages/skill-tasks/dispositions';
import useTask from '@/pages/skill-tasks/use-task';
import type { Finding } from '@/services/ant-design-pro/api';
import type { Run } from '@/services/axivow/assessments';
import AffectedEndpoints from './affected-endpoints';
import DispositionModal from './disposition-modal';
import FindingsPanel from './findings-panel';
import {
  detectorName,
  dispositionColors,
  dispositionLabels,
  dispositionState,
  isCoverageCategory,
  isTerminal,
  shortPath,
  taskStateColor,
  taskStateLabels,
  versionName,
} from './presentation';
import ReportSummary, { Coverage, SourceInfo } from './report-summary';
import RestoreModal from './restore-modal';
import RuntimeInvocations from './runtime-invocations';
import StructureView, { type StructureNode } from './structure-view';
import styles from './style.module.less';

export default function SkillTaskDetail() {
  const intl = useIntl();
  const { taskId } = useParams<{ taskId: string }>();
  const access = useAccess();
  const data = useTask(taskId);
  const [open, setOpen] = useState(false);
  const [created, setCreated] = useState<Run>();
  const [tab, setTab] = useState('report');
  const [focusFinding, setFocusFinding] = useState<Finding>();
  const [disposeOpen, setDisposeOpen] = useState(false);
  const [restoreOpen, setRestoreOpen] = useState(false);
  const { task } = data;
  const disposition = dispositionState(task?.disposition);
  // 结构图的风险节点复用详情页的 focusFinding 机制：切换页签并打开风险抽屉。
  const openStructureFinding = (node: StructureNode) => {
    const finding = node.findingId
      ? data.findings.find((item) => item.id === node.findingId)
      : data.findings.find(
          (item) => item.file === node.file && item.line === node.line,
        );
    if (finding) setFocusFinding(finding);
    setTab('findings');
  };
  return (
    <div className={styles.page}>
      <Link className={styles.back} to="/detection/skills">
        <ArrowLeftOutlined />{' '}
        {intl.formatMessage({
          id: 'pages.skills.detail.backToSkills',
          defaultMessage: '返回 Skill 检测',
        })}
      </Link>
      <header className={styles.header}>
        <div className={styles.identity}>
          <div className={styles.skillIcon}>
            <SafetyCertificateOutlined />
          </div>
          <div>
            <h1>
              {task
                ? skillName(task.asset_name)
                : intl.formatMessage({
                    id: 'pages.skills.detail.taskTitle',
                    defaultMessage: '检测任务',
                  })}
            </h1>
            <p>
              {task
                ? `${versionName({ version: task.version, content_hash: task.content_hash })} · ${task.detectors.map(detectorName).join(' + ')} · ${new Date(task.created_at).toLocaleString(intl.locale)}`
                : intl.formatMessage({
                    id: 'pages.skills.detail.loading',
                    defaultMessage: '正在加载…',
                  })}
            </p>
            {task && (
              <p className={styles.headerSource}>
                <DesktopOutlined />
                {task.endpoint_hostname ||
                  intl.formatMessage({
                    id: 'pages.skills.detail.sourceEndpointUnknown',
                    defaultMessage: '来源终端未知',
                  })}
                {task.agent_product
                  ? ` · ${productName(task.agent_product)}`
                  : ''}
                {task.source_path && (
                  <>
                    {' · '}
                    <code title={task.source_path}>
                      {shortPath(task.source_path)}
                    </code>
                  </>
                )}
              </p>
            )}
          </div>
        </div>
        <div className={styles.headerActions}>
          {task && (
            <Tag color={taskStateColor(task.state)}>
              {taskStateLabels[task.state]}
            </Tag>
          )}
          <Button
            icon={<ReloadOutlined />}
            onClick={() => void data.load()}
            loading={data.loading}
          >
            {intl.formatMessage({
              id: 'pages.skills.detail.refresh',
              defaultMessage: '刷新',
            })}
          </Button>
          {task && disposition !== 'none' && disposition !== 'restored' && (
            <Tag color={dispositionColors[disposition]}>
              {dispositionLabels[disposition]}
            </Tag>
          )}
          {task &&
            isTerminal(task.state) &&
            access.canActions &&
            disposition !== 'quarantined' &&
            disposition !== 'deleted' &&
            disposition !== 'pending' && (
              <Button
                danger
                icon={<StopOutlined />}
                onClick={() => setDisposeOpen(true)}
              >
                {intl.formatMessage({
                  id: 'pages.skills.detail.dispose',
                  defaultMessage: '处置',
                })}
              </Button>
            )}
          {task &&
            disposition === 'quarantined' &&
            task.disposition?.action_id &&
            access.canActions && (
              <Button
                icon={<UndoOutlined />}
                onClick={() => setRestoreOpen(true)}
              >
                {intl.formatMessage({
                  id: 'pages.skills.detail.restore',
                  defaultMessage: '恢复',
                })}
              </Button>
            )}
          {data.active && access.canRunAssessments ? (
            <Popconfirm
              title={intl.formatMessage({
                id: 'pages.skills.detail.cancelConfirm',
                defaultMessage: '取消本次检测？',
              })}
              onConfirm={() => data.cancel()}
            >
              <Button loading={data.busy}>
                {intl.formatMessage({
                  id: 'pages.skills.detail.cancelAssessment',
                  defaultMessage: '取消检测',
                })}
              </Button>
            </Popconfirm>
          ) : (
            access.canRunAssessments && (
              <Button
                type="primary"
                onClick={() => setOpen(true)}
                disabled={!task}
              >
                {intl.formatMessage({
                  id: 'pages.skills.detail.rescan',
                  defaultMessage: '重新检测',
                })}
              </Button>
            )
          )}
        </div>
      </header>
      {created && (
        <Alert
          type="success"
          title={intl.formatMessage({
            id: 'pages.skills.detail.created',
            defaultMessage: '检测任务已创建',
          })}
          closable={{ onClose: () => setCreated(undefined) }}
          action={
            <Link to={`/detection/skills/tasks/${created.id}`}>
              {intl.formatMessage({
                id: 'pages.skills.detail.viewNewTask',
                defaultMessage: '查看新任务',
              })}
            </Link>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      {data.error && (
        <Alert
          type="error"
          title={data.error}
          action={
            <Button onClick={() => void data.load()}>
              {intl.formatMessage({
                id: 'pages.skills.detail.retry',
                defaultMessage: '重试',
              })}
            </Button>
          }
          style={{ marginBottom: 16 }}
        />
      )}
      {data.loading && !task ? (
        <Skeleton active />
      ) : (
        task && (
          <Tabs
            activeKey={tab}
            onChange={(key) => {
              setTab(key);
              if (key !== 'findings') setFocusFinding(undefined);
            }}
            items={[
              {
                key: 'report',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.tab.report',
                  defaultMessage: '检测报告',
                }),
                children: (
                  <div className={styles.layout}>
                    <main className={styles.main}>
                      <ReportSummary
                        run={task}
                        findings={data.findings}
                        onStart={() => setOpen(true)}
                        canStart={access.canRunAssessments && !data.active}
                        onOpenFindings={(finding) => {
                          setFocusFinding(finding);
                          setTab('findings');
                        }}
                      />
                      <SandboxEvidencePanel
                        assessmentId={task.id}
                        findings={data.findings}
                      />
                    </main>
                    <aside className={styles.aside}>
                      <SourceInfo task={task} />
                      <AffectedEndpoints task={task} />
                      <RuntimeInvocations assetId={task.asset_id} />
                      <Coverage run={task} />
                    </aside>
                  </div>
                ),
              },
              {
                key: 'findings',
                label: intl.formatMessage(
                  {
                    id: 'pages.skills.detail.tab.findings',
                    defaultMessage: '风险发现 · {count}',
                  },
                  {
                    count: data.findings.filter(
                      (finding) => !isCoverageCategory(finding.category),
                    ).length,
                  },
                ),
                children: (
                  <FindingsPanel
                    assetId={task.asset_id}
                    runId={task.id}
                    refreshKey={data.revision}
                    hasRun
                    complete={task.state === 'completed'}
                    canTriage={access.canTriageFindings}
                    onChanged={() => void data.load()}
                    focusFinding={focusFinding}
                    onFocusHandled={() => setFocusFinding(undefined)}
                  />
                ),
              },
              {
                key: 'structure',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.tab.structure',
                  defaultMessage: '结构',
                }),
                children: (
                  <section className={styles.panel}>
                    <StructureView
                      assessmentId={task.id}
                      contentHash={task.content_hash}
                      onOpenFinding={openStructureFinding}
                    />
                  </section>
                ),
              },
              {
                key: 'dispositions',
                label: intl.formatMessage({
                  id: 'pages.skills.detail.tab.dispositions',
                  defaultMessage: '处置记录',
                }),
                children: (
                  <section className={styles.panel}>
                    <Dispositions taskId={task.id} refreshKey={data.revision} />
                  </section>
                ),
              },
            ]}
          />
        )
      )}
      {task && (
        <DispositionModal
          open={disposeOpen}
          task={task}
          onClose={() => setDisposeOpen(false)}
          onDone={() => void data.load()}
        />
      )}
      {task && disposition === 'quarantined' && task.disposition?.action_id && (
        <RestoreModal
          open={restoreOpen}
          task={task}
          quarantineActionID={task.disposition.action_id}
          onClose={() => setRestoreOpen(false)}
          onDone={() => void data.load()}
        />
      )}
      <AssessmentCreateDrawer
        open={open}
        assetId={task?.asset_id}
        versionId={task?.asset_version_id}
        onClose={() => setOpen(false)}
        onCreated={setCreated}
      />
    </div>
  );
}
