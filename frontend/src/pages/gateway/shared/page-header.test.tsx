import { App as AntApp } from 'antd';
import { describe, expect, it } from 'vitest';
import { page } from 'vitest/browser';

import { render } from 'vitest-browser-react';
import { PageHeader } from './index';

// S1 的第三个消费者：gateway/shared 通过 PageHeader 复用共享 PageHeading。
describe('Gateway PageHeader', () => {
  it('renders the shared heading with title and description', async () => {
    await render(
      <AntApp>
        <PageHeader title="网关" description="模型请求与响应安全代理" />
      </AntApp>,
    );
    await expect.element(page.getByRole('heading', { level: 1 })).toHaveTextContent('网关');
    await expect.element(page.getByText('模型请求与响应安全代理')).toBeVisible();
  });

  it('keeps actions clickable', async () => {
    let clicked = 0;
    await render(
      <AntApp>
        <PageHeader
          title="请求"
          actions={<button type="button" onClick={() => (clicked += 1)}>刷新数据</button>}
        />
      </AntApp>,
    );
    await page.getByRole('button', { name: '刷新数据' }).click();
    expect(clicked).toBe(1);
  });

  it('renders exactly one header', async () => {
    const { container } = await render(
      <AntApp>
        <PageHeader title="路由" />
      </AntApp>,
    );
    expect(container.querySelectorAll('header')).toHaveLength(1);
  });
});
