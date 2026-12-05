import { getIntl } from '@umijs/max';
import { useCallback, useEffect, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import type { Disposition, SkillTask } from '@/services/axivow/assessments';
import {
  cancelAssessment,
  getRunFindings,
  getSkillTask,
  getTaskDispositions,
} from '@/services/axivow/assessments';
import { isTerminal } from '../skills/detail/presentation';
export default function useTask(id?: string) {
  const [task, setTask] = useState<SkillTask>();
  const [findings, setFindings] = useState<Finding[]>([]);
  const [dispositions, setDispositions] = useState<Disposition[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const load = useCallback(async () => {
    if (!id) return;
    setError('');
    try {
      const current = await getSkillTask(id);
      setTask(current);
      const [results, records] = await Promise.all([
        getRunFindings(current.asset_id, id),
        getTaskDispositions(id),
      ]);
      setFindings(results);
      setDispositions(records.items);
    } catch {
      setError(
        getIntl().formatMessage({
          id: 'pages.skillTasks.detailLoadFailed',
          defaultMessage: '任务详情加载失败，请重试',
        }),
      );
    } finally {
      setLoading(false);
    }
  }, [id]);
  useEffect(() => {
    setTask(undefined);
    setFindings([]);
    setDispositions([]);
    setLoading(true);
    void load();
  }, [load]);
  const active = Boolean(task && !isTerminal(task.state));
  useEffect(() => {
    if (!id || !active) return;
    let disposed = false;
    let timer: ReturnType<typeof setTimeout>;
    const poll = async () => {
      try {
        const current = await getSkillTask(id);
        if (disposed) return;
        setTask(current);
        if (isTerminal(current.state)) {
          await load();
          return;
        }
      } catch {
        if (!disposed)
          setError(
            getIntl().formatMessage({
              id: 'pages.skillTasks.connectionInterrupted',
              defaultMessage: '连接暂时中断，正在恢复任务状态',
            }),
          );
      }
      if (!disposed) timer = setTimeout(poll, 2500);
    };
    timer = setTimeout(poll, 1500);
    return () => {
      disposed = true;
      clearTimeout(timer);
    };
  }, [id, active, load]);
  const cancel = async () => {
    if (!id) return;
    setBusy(true);
    try {
      await cancelAssessment(id);
      await load();
    } catch {
      setError(
        getIntl().formatMessage({
          id: 'pages.skillTasks.cancelFailed',
          defaultMessage: '取消任务失败，请重试',
        }),
      );
    } finally {
      setBusy(false);
    }
  };
  return {
    task,
    findings,
    dispositions,
    loading,
    busy,
    error,
    load,
    cancel,
    active,
  };
}
