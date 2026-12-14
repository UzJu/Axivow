import { useIntl } from '@umijs/max';
import { Alert, App, Button, Form, Modal, Steps, Tooltip } from 'antd';
import type { Dayjs } from 'dayjs';
import { useEffect, useMemo, useRef, useState } from 'react';
import { listAgentReleases } from '@/services/ant-design-pro/api';
import { apiErrorMessage } from '@/services/axivow/actions';
import {
  type CreateRolloutInput,
  createRollout,
  type RolloutPreflightResult,
  rolloutErrorBody,
} from '@/services/axivow/rollouts';
import {
  buildCreateInput,
  type CreateWizardProps,
  INITIAL_VALUES,
  type WizardValues,
} from './create-wizard-input';
import { CreateWizardStepConfirm } from './create-wizard-step-confirm';
import { CreateWizardStepScope } from './create-wizard-step-scope';
import { CreateWizardStepWaves } from './create-wizard-step-waves';
import { uniqueVersions } from './model';
import { type EndpointGroup, listEndpointGroups } from './service';

export type { PreviewWaveRow } from './create-wizard-preflight';
export {
  PreflightIssueList,
  PreflightScopeSummary,
  PreflightWaveTable,
} from './create-wizard-preflight';
export type { CreateWizardProps, WizardValues };
export { buildCreateInput };

const STEP_ITEMS = [
  {
    id: 'pages.rollouts.wizard.stepScope',
    defaultMessage: '版本与范围',
  },
  {
    id: 'pages.rollouts.wizard.stepWaves',
    defaultMessage: '批次与推进',
  },
  {
    id: 'pages.rollouts.wizard.stepPreflight',
    defaultMessage: '预检与确认',
  },
];

export default function CreateWizard({
  open,
  onClose,
  onCreated,
}: CreateWizardProps) {
  const intl = useIntl();
  const { message } = App.useApp();
  const [form] = Form.useForm<WizardValues>();
  // 每次打开/关闭、字段变化或重新发起预检都递增；迟到的响应代次不匹配时丢弃，
  // 避免旧会话的预览重新启用「创建」。
  const preflightGeneration = useRef(0);
  const [step, setStep] = useState(0);
  const [versions, setVersions] = useState<string[]>([]);
  const [groups, setGroups] = useState<EndpointGroup[]>([]);
  const [optionsLoading, setOptionsLoading] = useState(false);
  const [optionsError, setOptionsError] = useState('');
  const [checking, setChecking] = useState(false);
  const [creating, setCreating] = useState(false);
  const [preflight, setPreflight] = useState<RolloutPreflightResult | null>(
    null,
  );
  const [preflightInput, setPreflightInput] =
    useState<CreateRolloutInput | null>(null);

  const timeZone = useMemo(
    () => Intl.DateTimeFormat().resolvedOptions().timeZone,
    [],
  );

  useEffect(() => {
    // 打开和关闭都会使在途预检失效；重开时同时清掉上一轮的 loading 状态。
    preflightGeneration.current += 1;
    setChecking(false);
    setCreating(false);
    if (!open) return;
    let alive = true;
    form.resetFields();
    setStep(0);
    setPreflight(null);
    setPreflightInput(null);
    setOptionsError('');
    setOptionsLoading(true);
    Promise.all([listAgentReleases(), listEndpointGroups()])
      .then(([releaseResult, groupResult]) => {
        if (!alive) return;
        setVersions(uniqueVersions(releaseResult.items ?? []));
        setGroups(groupResult.items ?? []);
      })
      .catch((error) => {
        if (!alive) return;
        setVersions([]);
        setGroups([]);
        setOptionsError(
          apiErrorMessage(
            error,
            intl.formatMessage({
              id: 'pages.rollouts.wizard.loadOptionsFailed',
              defaultMessage: '加载发布版本或设备组失败',
            }),
          ),
        );
      })
      .finally(() => {
        if (alive) setOptionsLoading(false);
      });
    return () => {
      alive = false;
    };
  }, [open, form]);

  const preflightOk = Boolean(
    preflight?.ok && preflight.issues.length === 0 && preflightInput !== null,
  );

  const versionOptions = useMemo(
    () => versions.map((version) => ({ value: version, label: `v${version}` })),
    [versions],
  );
  const groupNames = useMemo(
    () => new Map(groups.map((group) => [group.id, group.name])),
    [groups],
  );

  const watchedWaves = Form.useWatch('waves', form) as
    | { percent?: number }[]
    | undefined;
  const watchedThreshold = Form.useWatch('failure_threshold', form) as
    | number
    | undefined;
  const watchedAutoAdvance = Form.useWatch('auto_advance', form) as
    | boolean
    | undefined;
  const watchedWindow = Form.useWatch('window', form) as
    | [Dayjs | null, Dayjs | null]
    | null
    | undefined;
  const watchedGroups = Form.useWatch('group_ids', form) as
    | string[]
    | undefined;
  const watchedVersion = Form.useWatch('target_version', form) as
    | string
    | undefined;
  const watchedRollback = Form.useWatch('rollback_version', form) as
    | string
    | undefined;

  const waves = watchedWaves ?? [];
  const waveTotal = waves.reduce((sum, wave) => sum + (wave?.percent ?? 0), 0);
  const previewWaves = preflight?.preview?.waves;
  const zeroTargetWaves = (previewWaves ?? []).filter(
    (wave) => wave.endpoints === 0,
  );

  const runPreflight = async (): Promise<boolean> => {
    const values = form.getFieldsValue(true) as WizardValues;
    const input = buildCreateInput(values, true);
    const generation = preflightGeneration.current + 1;
    preflightGeneration.current = generation;
    setChecking(true);
    try {
      const result = await createRollout(input);
      if (generation !== preflightGeneration.current) return false;
      setPreflight(result);
      setPreflightInput(result.ok && result.issues.length === 0 ? input : null);
      return true;
    } catch (error) {
      if (generation !== preflightGeneration.current) return false;
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        setPreflight({ ok: false, issues: body.issues, preview: null });
        setPreflightInput(null);
        return true;
      }
      setPreflight(null);
      setPreflightInput(null);
      message.error(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.rollouts.wizard.preflightFailed',
            defaultMessage: '预检失败',
          }),
        ),
      );
      return false;
    } finally {
      // 只有仍是最后一次预检时才结束 loading；被取代的请求不覆盖新的状态。
      if (generation === preflightGeneration.current) setChecking(false);
    }
  };

  const goNext = async () => {
    if (step === 0) {
      try {
        await form.validateFields(['target_version', 'group_ids']);
      } catch {
        return;
      }
      setStep(1);
      return;
    }
    if (step === 1) {
      try {
        await form.validateFields(['waves', 'failure_threshold']);
      } catch {
        return;
      }
      if (await runPreflight()) setStep(2);
    }
  };

  const applyHalfSplit = () => {
    // 比例调整由用户点击确认；这里只写入表单，仍需重新预检。
    form.setFieldsValue({ waves: [{ percent: 50 }, { percent: 50 }] });
    setStep(1);
  };

  const create = async () => {
    if (creating || checking || !preflightOk || !preflightInput) return;
    setCreating(true);
    try {
      const result = await createRollout({ ...preflightInput, dry_run: false });
      if (!result.rollout) {
        message.error(
          intl.formatMessage({
            id: 'pages.rollouts.wizard.createNoRollout',
            defaultMessage: '创建失败：服务端未返回计划',
          }),
        );
        return;
      }
      const createdStarted = Boolean(result.rollout.started_at);
      const createdAutoPending =
        !createdStarted && Boolean(result.rollout.auto_advance);
      message.success(
        intl.formatMessage(
          {
            id: createdStarted
              ? 'pages.rollouts.wizard.createdStarted'
              : createdAutoPending
                ? 'pages.rollouts.wizard.createdAutoPending'
                : 'pages.rollouts.wizard.created',
            defaultMessage: createdStarted
              ? '升级计划已创建并已启动第 1 批（目标版本 v{version}）'
              : createdAutoPending
                ? '升级计划已创建，将在执行窗口开始后自动启动第 1 批（目标版本 v{version}）'
                : '升级计划已创建，请在详情页启动第 1 批（目标版本 v{version}）',
          },
          { version: result.rollout.target_version },
        ),
      );
      onCreated(result.rollout);
      onClose();
    } catch (error) {
      const body = rolloutErrorBody(error);
      if (body.issues.length > 0) {
        // 保留表单输入和已有预览，只替换问题列表。
        setPreflight({
          ok: false,
          issues: body.issues,
          preview: preflight?.preview ?? null,
        });
      }
      message.error(
        apiErrorMessage(
          error,
          intl.formatMessage({
            id: 'pages.rollouts.wizard.createFailed',
            defaultMessage: '创建升级计划失败',
          }),
        ),
      );
    } finally {
      setCreating(false);
    }
  };

  const cancelBlocked = checking || creating;

  const footer = (() => {
    if (step === 0) {
      return [
        <Button key="cancel" disabled={cancelBlocked} onClick={onClose}>
          {intl.formatMessage({
            id: 'common.action.cancel',
            defaultMessage: '取消',
          })}
        </Button>,
        <Button key="next" type="primary" onClick={() => void goNext()}>
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.next',
            defaultMessage: '下一步',
          })}
        </Button>,
      ];
    }
    if (step === 1) {
      return [
        <Button key="back" disabled={checking} onClick={() => setStep(0)}>
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.previous',
            defaultMessage: '上一步',
          })}
        </Button>,
        <Button
          key="next"
          type="primary"
          loading={checking}
          onClick={() => void goNext()}
        >
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.next',
            defaultMessage: '下一步',
          })}
        </Button>,
      ];
    }
    return [
      <Button
        key="back"
        disabled={checking || creating}
        onClick={() => setStep(1)}
      >
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.previous',
          defaultMessage: '上一步',
        })}
      </Button>,
      <Button
        key="recheck"
        loading={checking}
        disabled={creating}
        onClick={() => void runPreflight()}
      >
        {intl.formatMessage({
          id: 'pages.rollouts.wizard.recheck',
          defaultMessage: '重新预检',
        })}
      </Button>,
      <Tooltip
        key="create-tip"
        title={
          preflightOk
            ? intl.formatMessage({
                id: watchedAutoAdvance
                  ? 'pages.rollouts.wizard.createHintReadyAuto'
                  : 'pages.rollouts.wizard.createHintReady',
                defaultMessage: watchedAutoAdvance
                  ? '创建后自动启动第 1 批并投递升级 offer；执行窗口未开始时等窗口开始后自动启动'
                  : '创建后计划处于进行中但未启动，不会自动投递',
              })
            : intl.formatMessage({
                id: 'pages.rollouts.wizard.createHintBlocked',
                defaultMessage: '预检通过后才能创建',
              })
        }
      >
        <Button
          type="primary"
          disabled={!preflightOk || checking}
          loading={creating}
          onClick={() => void create()}
        >
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.create',
            defaultMessage: '创建计划',
          })}
        </Button>
      </Tooltip>,
    ];
  })();

  return (
    <Modal
      open={open}
      title={intl.formatMessage({
        id: 'pages.rollouts.wizard.title',
        defaultMessage: '创建升级计划',
      })}
      width={880}
      onCancel={() => {
        if (!cancelBlocked) onClose();
      }}
      destroyOnHidden
      footer={footer}
      styles={{
        body: { maxHeight: '62vh', overflowY: 'auto', paddingRight: 8 },
      }}
    >
      {optionsError ? (
        <Alert
          type="error"
          showIcon
          title={intl.formatMessage({
            id: 'pages.rollouts.wizard.optionsLoadFailedTitle',
            defaultMessage: '发布索引或设备组加载失败',
          })}
          description={intl.formatMessage(
            {
              id: 'pages.rollouts.wizard.optionsLoadFailedDesc',
              defaultMessage: '{error}。修正后可关闭窗口重试。',
            },
            { error: optionsError },
          )}
          style={{ marginBottom: 12 }}
        />
      ) : null}
      <Steps
        current={step}
        size="small"
        items={STEP_ITEMS.map((item) => ({
          title: intl.formatMessage(item),
        }))}
        onChange={(next) => {
          // 只能回到已完成的步骤；向前必须经过校验与预检。
          if (next < step && !cancelBlocked) setStep(next);
        }}
        style={{ marginBottom: 20 }}
      />
      <Form
        form={form}
        layout="vertical"
        requiredMark={false}
        initialValues={INITIAL_VALUES}
        onValuesChange={() => {
          // 任一字段变化后旧预检结果（含在途请求）失效，避免用过期预览创建计划。
          preflightGeneration.current += 1;
          setChecking(false);
          setPreflight(null);
          setPreflightInput(null);
        }}
      >
        <div style={{ display: step === 0 ? 'block' : 'none' }}>
          <CreateWizardStepScope
            versionOptions={versionOptions}
            groups={groups}
            optionsLoading={optionsLoading}
            preflight={preflight}
          />
        </div>
        <div style={{ display: step === 1 ? 'block' : 'none' }}>
          <CreateWizardStepWaves
            previewWaves={previewWaves}
            zeroTargetWaves={zeroTargetWaves}
            waveTotal={waveTotal}
            applyHalfSplit={applyHalfSplit}
            timeZone={timeZone}
          />
        </div>
        <div style={{ display: step === 2 ? 'block' : 'none' }}>
          <CreateWizardStepConfirm
            checking={checking}
            preflight={preflight}
            preflightOk={preflightOk}
            runPreflight={runPreflight}
            watchedVersion={watchedVersion}
            watchedGroups={watchedGroups}
            groupNames={groupNames}
            waves={waves}
            watchedAutoAdvance={watchedAutoAdvance}
            watchedWindow={watchedWindow}
            watchedThreshold={watchedThreshold}
            watchedRollback={watchedRollback}
            previewWaves={previewWaves}
            zeroTargetWaves={zeroTargetWaves}
            applyHalfSplit={applyHalfSplit}
          />
        </div>
      </Form>
    </Modal>
  );
}
