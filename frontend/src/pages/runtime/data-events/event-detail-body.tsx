import { useIntl, useModel } from '@umijs/max';
import { App, Flex, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import {
  revealSensitiveOriginal,
  type SensitiveRevealResponse,
} from '@/services/axivow/sensitive-reveal';
import { buildEvidence, revealKey } from './detail-common';
import {
  AttributionSection,
  MetadataSection,
  PolicyActionSection,
} from './detail-sections';
import EvidenceSection from './event-evidence';
import type { SensitiveEventView } from './shared';

export default function EventDetailBody({
  event,
}: {
  event: SensitiveEventView;
}) {
  const intl = useIntl();
  const { message } = App.useApp();
  const { initialState } = useModel('@@initialState');
  const canReveal =
    initialState?.currentUser?.permissions?.includes('dlp:reveal') ?? false;
  const [revealed, setRevealed] = useState<
    Record<string, SensitiveRevealResponse>
  >({});
  const [revealingKey, setRevealingKey] = useState<string | null>(null);
  const [noSample, setNoSample] = useState(false);
  const hideTimers = useRef<Record<string, ReturnType<typeof setTimeout>>>({});

  useEffect(() => {
    const timers = hideTimers.current;
    return () => {
      for (const timer of Object.values(timers)) clearTimeout(timer);
    };
  }, []);

  const clearRevealTimer = (key: string) => {
    const timer = hideTimers.current[key];
    if (timer) {
      clearTimeout(timer);
      delete hideTimers.current[key];
    }
  };

  const hideRevealed = (key: string) => {
    clearRevealTimer(key);
    setRevealed((prev) => {
      const next = { ...prev };
      delete next[key];
      return next;
    });
  };

  const copy = async (text: string, label: string) => {
    try {
      await navigator.clipboard.writeText(text);
      message.success(
        intl.formatMessage(
          {
            id: 'pages.runtime.dataEvents.detail.copied',
            defaultMessage: '已复制{label}',
          },
          { label },
        ),
      );
    } catch {
      message.error(
        intl.formatMessage({
          id: 'pages.runtime.dataEvents.detail.copyFailed',
          defaultMessage: '复制失败，请手动选择文本',
        }),
      );
    }
  };

  const reveal = async (field: string, category: string) => {
    const key = revealKey(field, category);
    if (revealed[key]) {
      hideRevealed(key);
      return;
    }
    setRevealingKey(key);
    try {
      const result = await revealSensitiveOriginal(
        event.event_id,
        field,
        category,
      );
      setRevealed((prev) => ({ ...prev, [key]: result }));
      clearRevealTimer(key);
      // 原文只在内存中短暂展示，60 秒后自动隐藏。
      hideTimers.current[key] = setTimeout(() => {
        setRevealed((prev) => {
          const next = { ...prev };
          delete next[key];
          return next;
        });
        delete hideTimers.current[key];
      }, 60_000);
    } catch (err) {
      // 统一错误提示由 requestErrorConfig 处理；409 表示该事件没有原文样本，
      // 在证据区给出开启入口，避免只看到一条无法执行的报错。
      const status = (err as { response?: { status?: number } })?.response
        ?.status;
      if (status === 409) setNoSample(true);
    } finally {
      setRevealingKey(null);
    }
  };

  return (
    <Flex vertical gap={20}>
      <EvidenceSection
        event={event}
        rows={buildEvidence(event)}
        revealed={revealed}
        revealingKey={revealingKey}
        canReveal={canReveal}
        noSample={noSample}
        onReveal={reveal}
        onHide={hideRevealed}
        onCopy={copy}
      />
      <PolicyActionSection event={event} />
      <AttributionSection event={event} />
      <MetadataSection event={event} />
      {canReveal ? (
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'pages.runtime.dataEvents.detail.revealNote',
            defaultMessage:
              '原文仅在策略留存样本且账号具备 dlp:reveal 权限时可见；每次查看均记录审计，并在 60 秒后自动隐藏。',
          })}
        </Typography.Text>
      ) : null}
    </Flex>
  );
}
