import { Button } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { page } from 'vitest/browser';
import { render } from 'vitest-browser-react';
import { PageHeading, SecurityPage } from './index';

describe('PageHeading', () => {
  it('renders icon, title and subtitle', async () => {
    await render(
      <PageHeading
        icon={<span data-testid="heading-icon">i</span>}
        title="终端资产"
        subtitle="从电脑终端追踪 AI Agent"
      />,
    );
    await expect
      .element(page.getByRole('heading', { level: 1 }))
      .toHaveTextContent('终端资产');
    await expect
      .element(page.getByText('从电脑终端追踪 AI Agent'))
      .toBeVisible();
    await expect.element(page.getByTestId('heading-icon')).toBeVisible();
  });

  it('omits the aside when neither meta nor actions are given', async () => {
    const { container } = await render(
      <PageHeading icon={<span>i</span>} title="无附加区" />,
    );
    expect(container.querySelectorAll('header')).toHaveLength(1);
    expect(container.querySelector('header')?.children).toHaveLength(1);
  });

  it('keeps meta and actions visible and clickable', async () => {
    const onClick = vi.fn();
    await render(
      <PageHeading
        icon={<span>i</span>}
        title="Gateway"
        meta={<span>最近同步 12:00</span>}
        actions={
          <Button type="primary" onClick={onClick}>
            刷新数据
          </Button>
        }
      />,
    );
    await expect.element(page.getByText('最近同步 12:00')).toBeVisible();
    await page.getByRole('button', { name: '刷新数据' }).click();
    expect(onClick).toHaveBeenCalledTimes(1);
  });

  it('does not wrap the heading in a page container', async () => {
    const { container } = await render(
      <PageHeading icon={<span>i</span>} title="仅页头" />,
    );
    expect(container.querySelectorAll('header')).toHaveLength(1);
    // PageHeading 直接输出 header，不再套一层页面容器。
    expect(container.firstElementChild?.tagName).toBe('HEADER');
  });
});

describe('SecurityPage', () => {
  it('renders exactly one header and reuses PageHeading', async () => {
    const { container } = await render(
      <SecurityPage icon={<span>i</span>} title="审计" subtitle="组织审计事件">
        <div data-testid="page-body">正文</div>
      </SecurityPage>,
    );
    expect(container.querySelectorAll('header')).toHaveLength(1);
    await expect
      .element(page.getByRole('heading', { level: 1 }))
      .toHaveTextContent('审计');
    await expect.element(page.getByTestId('page-body')).toBeVisible();
  });

  it('does not nest a second page container for normal pages', async () => {
    const { container } = await render(
      <SecurityPage icon={<span>i</span>} title="策略">
        <div>子内容</div>
      </SecurityPage>,
    );
    // 页面容器 → header → children，只出现一个 header，没有第二层容器。
    const page_ = container.firstElementChild;
    expect(page_?.tagName).toBe('DIV');
    expect(page_?.querySelectorAll('header')).toHaveLength(1);
    expect(container.querySelectorAll('header')).toHaveLength(1);
  });
});
