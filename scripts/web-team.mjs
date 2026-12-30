// node scripts/web-team.mjs ./pichat /path/to/playwright/index.mjs /path/to/chrome [output-dir]
import assert from 'node:assert/strict'
import { runViews } from './visual-test.mjs'

await runViews(async ({ page, engine, api, post, base, messages, screenshot }) => {
  const manager = (await post('核对两份资料。')).author.id
  const pair = async name => {
    const invite = await api('/pairing-codes', {})
    return (await api('/pair', { code: invite.code, name, platform: 'codex' })).agent.id
  }
  const lead = await pair('研究总监')
  const reports = [await pair('数据分析'), await pair('费用核算')]
  const assign = (id, helperIds) => api('/agents/' + id + '/helpers', { helperIds }, false, 'PUT')
  await assign(lead, [manager])
  await assign(manager, reports)
  const {run} = await api('/swarms', {action:'start', goal:'核对季度销售和费用', lead, urgent:true,
    steps:[{key:'sales', worker:manager, team:true, title:'安排两组核对，确认差额', needs:[]}]})
  const current = async id => (await api('/swarms/' + id, undefined, false, 'GET')).run
  const url = id => base + '/#/tasks/swarm/' + id
  const view = page.locator('[data-swarm]')
  const stage = text => view.getByText(text, { exact:true }).first().waitFor()
  await page.setViewportSize({width: 1160, height: 890})
  await page.goto(url(run.id), {waitUntil:'domcontentloaded'})
  await stage('待主管接单')
  await screenshot('before-accept')
  const taskId = run.steps[0].taskId
  await api('/tasks/' + taskId, {status:'doing'}, true, 'PATCH')
  await stage('已接单，待拆分')
  await view.locator('summary').filter({hasText:'安排两组核对'}).click()
  await view.getByRole('button', {name:'拆给直属团队'}).waitFor()
  assert.equal(await view.getByRole('button', {name:'临时分工'}).count(), 0)
  await screenshot('before-split')
  const {run: child} = await api('/swarms', {
    action:'branch', goal:'分头核对发票和销售记录', id:run.id, revision:(await current(run.id)).revision,
    step:'sales', taskId, steps:[
      {key:'sales', worker:reports[0], title:'核对季度销售记录', needs:[]},
      {key:'cost', worker:reports[1], title:'按发票核对实际费用', needs:[]},
    ],
  })
  await stage('已向下派工')
  await stage('已分派给 数据分析 · 费用核算')
  await stage('待接单 2 · 执行中 0 · 待审核 0')
  assert(!(await view.innerText()).includes('执行中 1'), 'a supervisor awaiting two receipts is not a running worker')
  await screenshot('delegated')
  for (const width of [320, 390]) {
    await page.setViewportSize({width,height:895})
    await stage('已分派给 数据分析 · 费用核算')
    assert(await view.evaluate(el => el.scrollWidth <= el.clientWidth + 1), 'overflow on ' + width)
  }
  await screenshot('delegated-mobile')
  const link = view.locator('a').filter({hasText:'已分派给 数据分析'})
  await link.click()
  await page.waitForURL(url(child.id))
  await stage('按发票核对实际费用')
  await stage('核对季度销售记录')
  await page.goBack()
  await stage('已向下派工')
  // The same hierarchy is a single goal. No extra work is created by
  // opening the overview or following a child plan back to the team.
  await page.goto(base+'/#/tasks')
  const list=page.locator('[data-goal-row]')
  await list.first().waitFor()
  assert.equal(await list.count(),1)
  assert.match(await list.innerText(),/数据分析、费用核算.*等待接单/)
  await list.click()
  const detail=page.locator('[data-goal]')
  await detail.waitFor()
  // The flowchart also has a details toggle. Count only the work
  // assignments, and check that the chart has its own working controls.
  const chart=detail.getByRole('region',{name:'主线流程',exact:true})
  await chart.getByText('展开任务详情与操作',{exact:true}).waitFor()
  const assignments=detail.locator('details[class~="group/part"]')
  const summaries=assignments.locator(':scope > summary')
  assert.equal(await summaries.count(),3)
  assert.equal(await summaries.filter({hasText:'待接单'}).count(),2)
  assert.equal(await summaries.filter({hasText:'已向下派工'}).count(),1)
  const sales = assignments.filter({hasText:'核对季度销售记录'})
  await sales.locator('summary').click()
  const expanded = await sales.innerText()
  assert.equal(expanded.split('核对季度销售记录').length,2)
  assert.equal(expanded.split('待接单').length,2)
  assert.equal(await sales.getByRole('link',{name:'协作详情',exact:true}).count(),1)
  await sales.locator('summary').click()
  for(const width of [320,390,768,1380]){
    await page.setViewportSize({width,height:895})
    assert(await detail.evaluate(el=>el.scrollWidth<=el.clientWidth+1))
    if (width===390 || width===1380) await screenshot('goal-'+width)
  }
  await page.getByPlaceholder('搜索目标、任务或成员').fill('无匹配')
  await page.getByText('没有匹配的任务',{exact:true}).waitFor()
  assert.equal(await detail.count(),0)
  await page.getByRole('button',{name:'清除筛选'}).click()
  await list.first().waitFor()
  await page.getByRole('radio',{name:'清单',exact:true}).click()
  const progress=page.getByRole('link',{name:'查看进度',exact:true})
  await progress.first().waitFor()
  assert.equal(await progress.count(),3)
  await progress.last().click()
  await detail.getByRole('heading',{name:run.goal}).waitFor()
  await detail.getByRole('link',{name:'协作详情',exact:true}).click()
  await stage('已向下派工')
  console.log('PASS',engine,'overview and list share the same goal, process, and accessible deep link')
  const control = async action => api('/swarms', {action, id:child.id, revision:(await current(child.id)).revision})
  await control('pause')
  await page.reload({waitUntil:'domcontentloaded'})
  await stage('子协作已暂停')
  await control('cancel')
  await stage('待重新分派')
  await stage('原负责人 数据分析 · 费用核算')
  assert.deepEqual(messages, [])
  console.log('PASS',engine,'supervisor acceptance, delegation, child receipts and navigation, pause and cancellation')
})
