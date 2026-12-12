import { getIntl } from '@umijs/max';
import { useCallback, useEffect, useState } from 'react';
import type { Finding } from '@/services/ant-design-pro/api';
import type { SkillTask } from '@/services/axivow/assessments';
import {
  cancelAssessment,
  getRunFindings,
  getSkillTask,
} from '@/services/axivow/assessments';
import { isTerminal } from '../skills/detail/presentation';
export default function useTask(id?: string) {
  const [task, setTask] = useState<SkillTask>();
  const [findings, setFindings] = useState<Finding[]>([]);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  // 每次成功重新加载后递增，供自行分页的子面板（处置记录）跟随刷新。
  const [revision, setRevision] = useState(0);
  const load = useCallback(async () => {
    if (!id) return;
    setError('');
    try {
      const current = await getSkillTask(id);
      setTask(current);
      // 检测报告、沙箱证据与结构图仍需要完整 findings；风险发现页签由
      // FindingsPanel 按游标自行分页，不再复用这份全量数据。
      const results = await getRunFindings(current.asset_id, id);
      setFindings(results);
      setRevision((value) => value + 1);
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
    loading,
    busy,
    error,
    revision,
    load,
    cancel,
    active,
  };
}
