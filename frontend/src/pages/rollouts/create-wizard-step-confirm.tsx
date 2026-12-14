import { useIntl } from '@umijs/max';
import { Button, Descriptions, Space, Typography } from 'antd';
import type { Dayjs } from 'dayjs';
import type {
  RolloutPreflightResult,
  RolloutPreviewWave,
} from '@/services/axivow/rollouts';
import {
  PreflightIssueList,
  PreflightWaveTable,
  preflightEndpointCounts,
} from './create-wizard-preflight';
import { formatWindow } from './model';

export function CreateWizardStepConfirm({
  checking,
  preflight,
  preflightOk,
  runPreflight,
  watchedVersion,
  watchedGroups,
  groupNames,
  waves,
  watchedAutoAdvance,
  watchedWindow,
  watchedThreshold,
  watchedRollback,
  previewWaves,
  zeroTargetWaves,
  applyHalfSplit,
}: {
  checking: boolean;
  preflight: RolloutPreflightResult | null;
  preflightOk: boolean;
  runPreflight: () => Promise<boolean>;
  watchedVersion?: string;
  watchedGroups?: string[];
  groupNames: Map<string, string>;
  waves: { percent?: number }[];
  watchedAutoAdvance?: boolean;
  watchedWindow?: [Dayjs | null, Dayjs | null] | null;
  watchedThreshold?: number;
  watchedRollback?: string;
  previewWaves?: RolloutPreviewWave[];
  zeroTargetWaves: RolloutPreviewWave[];
  applyHalfSplit: () => void;
}) {
  const intl = useIntl();
  const counts = preflight ? preflightEndpointCounts(preflight) : null;
  return (
    <>
      {checking ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.rollouts.wizard.checking',
            defaultMessage: '正在预检…',
          })}
        </Typography.Text>
      ) : null}
      {!checking && !preflight ? (
        <Space orientation="vertical">
          <Typography.Text type="secondary">
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.noPreflight',
              defaultMessage: '当前没有可用的预检结果，请重新预检。',
            })}
          </Typography.Text>
          <Button onClick={() => void runPreflight()}>
            {intl.formatMessage({
              id: 'pages.rollouts.wizard.recheck',
              defaultMessage: '重新预检',
            })}
          </Button>
        </Space>
      ) : null}
      {preflight ? (
        <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
          <div>
            <Typography.Text type={preflightOk ? 'success' : 'danger'}>
              {preflightOk
                ? intl.formatMessage({
                    id: 'pages.rollouts.wizard.preflightPassed',
                    defaultMessage: '预检通过',
                  })
                : intl.formatMessage({
                    id: 'pages.rollouts.wizard.preflightFailedTitle',
                    defaultMessage: '预检未通过',
                  })}
            </Typography.Text>
            <Typography.Text type="secondary">
              {preflightOk
                ? intl.formatMessage(
                    watchedAutoAdvance
                      ? {
                          id: 'pages.rollouts.wizard.preflightPassedDescAuto',
                          defaultMessage:
                            '。确认以下范围后创建计划；自动推进模式会在创建后立即启动第 1 批并投递升级 offer（执行窗口未开始时等窗口开始后启动）。',
                        }
                      : {
                          id: 'pages.rollouts.wizard.preflightPassedDesc',
                          defaultMessage:
                            '。确认以下范围后创建计划，创建不会自动投递。',
                        },
                  )
                : intl.formatMessage({
                    id: 'pages.rollouts.wizard.preflightFailedDesc',
                    defaultMessage: '。请返回上一步调整版本、范围或批次比例。',
                  })}
            </Typography.Text>
          </div>
          <PreflightIssueList result={preflight} />
          <Descriptions
            size="small"
            bordered
            column={{ xs: 1, sm: 2, lg: 3 }}
            items={[
              {
                key: 'version',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.targetVersion',
                  defaultMessage: '目标版本',
                }),
                children: watchedVersion
                  ? `v${watchedVersion}`
                  : intl.formatMessage({
                      id: 'pages.rollouts.wizard.notSelected',
                      defaultMessage: '未选择',
                    }),
              },
              {
                key: 'groups',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.groups',
                  defaultMessage: '设备组',
                }),
                children:
                  (watchedGroups ?? [])
                    .map((id) => groupNames.get(id) ?? id)
                    .join(
                      intl.formatMessage({
                        id: 'pages.rollouts.listSeparator',
                        defaultMessage: '、',
                      }),
                    ) ||
                  intl.formatMessage({
                    id: 'pages.rollouts.wizard.notSelected',
                    defaultMessage: '未选择',
                  }),
              },
              {
                key: 'total',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.candidateEndpoints',
                  defaultMessage: '候选终端',
                }),
                children: counts
                  ? intl.formatMessage(
                      {
                        id: 'pages.rollouts.count.endpoints',
                        defaultMessage: '{count} 台',
                      },
                      { count: counts.candidateTotal },
                    )
                  : '—',
              },
              {
                key: 'upgradable',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.upgradableCount',
                  defaultMessage: '可升级台数',
                }),
                children: counts
                  ? intl.formatMessage(
                      {
                        id: 'pages.rollouts.count.endpoints',
                        defaultMessage: '{count} 台',
                      },
                      { count: counts.upgradable },
                    )
                  : '—',
              },
              {
                key: 'waves',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.waveComposition',
                  defaultMessage: '批次构成',
                }),
                children:
                  waves.map((wave) => `${wave.percent ?? 0}%`).join(' / ') ||
                  '—',
              },
              {
                key: 'advance',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.advanceMode',
                  defaultMessage: '推进方式',
                }),
                children: watchedAutoAdvance
                  ? intl.formatMessage({
                      id: 'pages.rollouts.summary.auto',
                      defaultMessage: '自动推进',
                    })
                  : intl.formatMessage({
                      id: 'pages.rollouts.summary.manual',
                      defaultMessage: '手动推进',
                    }),
              },
              {
                key: 'window',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.windowShort',
                  defaultMessage: '执行窗口',
                }),
                children: formatWindow(
                  watchedWindow?.[0]?.toISOString(),
                  watchedWindow?.[1]?.toISOString(),
                ),
              },
              {
                key: 'threshold',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.thresholdShort',
                  defaultMessage: '失败阈值',
                }),
                children: `${watchedThreshold ?? 0}%`,
              },
              {
                key: 'rollback',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.rollbackVersionShort',
                  defaultMessage: '回滚版本',
                }),
                children: watchedRollback
                  ? `v${watchedRollback}`
                  : intl.formatMessage({
                      id: 'pages.rollouts.state.unspecified',
                      defaultMessage: '未指定',
                    }),
              },
              {
                key: 'behavior',
                label: intl.formatMessage({
                  id: 'pages.rollouts.wizard.afterCreate',
                  defaultMessage: '创建后行为',
                }),
                span: 3,
                children: intl.formatMessage(
                  watchedAutoAdvance
                    ? {
                        id: 'pages.rollouts.wizard.afterCreateDescAuto',
                        defaultMessage:
                          '计划创建后自动启动第 1 批并投递升级 offer（执行窗口未开始时由 Worker 在窗口开始后启动）；当前批全部终端结束后自动推进后续批次。',
                      }
                    : {
                        id: 'pages.rollouts.wizard.afterCreateDesc',
                        defaultMessage:
                          '计划以「进行中·未启动」创建，不会自动投递；需要在详情页点击「启动」激活第 1 批。',
                      },
                ),
              },
            ]}
          />
          <div>
            <Typography.Title level={5}>
              {intl.formatMessage({
                id: 'pages.rollouts.wizard.wavePreview',
                defaultMessage: '批次预览',
              })}
            </Typography.Title>
            <PreflightWaveTable
              waves={waves.map((wave, index) => ({
                seq: index + 1,
                percent: wave.percent,
                endpoints: previewWaves?.[index]?.endpoints,
              }))}
            />
          </div>
          {zeroTargetWaves.length > 0 ? (
            <Space size={8} wrap>
              <Typography.Text type="secondary">
                {intl.formatMessage(
                  {
                    id: 'pages.rollouts.wizard.zeroTargetWavesPreview',
                    defaultMessage:
                      '第 {seqs} 批无目标终端。若希望先升级一台，可改为两批各 50%。',
                  },
                  {
                    seqs: zeroTargetWaves.map((wave) => wave.seq).join('、'),
                  },
                )}
              </Typography.Text>
              <Button size="small" onClick={applyHalfSplit}>
                {intl.formatMessage({
                  id: 'pages.rollouts.wizard.applyHalfSplit',
                  defaultMessage: '改为两批各 50%',
                })}
              </Button>
            </Space>
          ) : null}
          {preflightOk ? (
            <Typography.Text type="secondary">
              {intl.formatMessage(
                watchedAutoAdvance
                  ? {
                      id: 'pages.rollouts.wizard.createOnlyHintAuto',
                      defaultMessage:
                        '点击「创建计划」会创建计划并自动启动第 1 批、投递 upgrade offer；执行窗口未开始时等窗口开始后再启动。',
                    }
                  : {
                      id: 'pages.rollouts.wizard.createOnlyHint',
                      defaultMessage:
                        '点击「创建计划」只保存计划，不会向任何终端投递 offer。',
                    },
              )}
            </Typography.Text>
          ) : null}
        </Space>
      ) : null}
    </>
  );
}
