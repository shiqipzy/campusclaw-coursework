import React, { useEffect, useRef, useState } from 'react';
import { createRoot } from 'react-dom/client';
import './classroom.css';

const tokenKey = 'campusclaw_token';
const labels = {pending:'等待批改', running:'批改中', succeeded:'批改完成', failed:'批改失败',
  suggested:'待确认', scheduled:'待复习', reviewed:'已复习', resolved:'已移出待复习'};

async function api(path, method = 'GET', body, signal) {
  const headers = {};
  const token = sessionStorage.getItem(tokenKey);
  if (token) headers.Authorization = 'Bearer ' + token;
  if (body) headers['Content-Type'] = 'application/json';
  const response = await fetch('/api' + path, { method, headers, body: body && JSON.stringify(body), signal });
  if (response.status === 401 && path !== '/login') {
    sessionStorage.removeItem(tokenKey);
    window.dispatchEvent(new Event('session-expired'));
  }
  if (!response.ok) {
    const data = await response.json().catch(() => ({}));
    throw new Error(data.error || '请求失败（' + response.status + '）');
  }
  return response.status === 204 || !response.headers.get('content-type')?.includes('json') ? null : response.json();
}

function ActionForm({ onSubmit, button, children, className }) {
  const [error, setError] = useState('');
  const [pending, setPending] = useState(false);
  async function submit(event) {
    event.preventDefault();
    const form = event.currentTarget;
    setPending(true);
    setError('');
    try { await onSubmit(Object.fromEntries(new FormData(form)), form); }
    catch (e) { setError(e.message); }
    finally { setPending(false); }
  }
  return <form onSubmit={submit} className={className}>
    {children}<button disabled={pending}>{pending ? '请稍候…' : button}</button>
    {error && <p className="error" role="alert">{error}</p>}
  </form>;
}

function SignIn({ onLogin }) {
  return <main className="signin"><article><h1>登录 CampusClaw</h1>
    <ActionForm button="登录" onSubmit={async fields => {
      const data = await api('/login', 'POST', fields);
      sessionStorage.setItem(tokenKey, data.token);
      onLogin(data.user);
    }}>
      <label>用户名<input required name="username" autoComplete="username" /></label>
      <label>密码<input required name="password" type="password" autoComplete="current-password" /></label>
    </ActionForm>
  </article></main>;
}

function Publish({ onPublished }) {
  return <details className="panel"><summary>发布作业</summary>
    <ActionForm button="发布" onSubmit={async (data, form) => {
      await api('/assignments','POST',{...data,max_score:Number(data.max_score),due_at:new Date(data.due_at).toISOString()});
      form.reset();
      await onPublished();
    }}>
      <label>标题<input name="title" required maxLength={120} /></label>
      <label>知识点<input name="topic" required maxLength={80} placeholder="如：一元一次方程" /></label>
      <label>题目<textarea name="question" required maxLength={4000} /></label>
      <label>评分标准<textarea name="rubric" required maxLength={4000} /></label>
      <div className="fields">
        <label>满分<input name="max_score" type="number" min={1} max={100} defaultValue={10} required /></label>
        <label>截止时间<input name="due_at" type="datetime-local" required /></label>
      </div>
    </ActionForm>
  </details>;
}

function Task({ id }) {
  const [task, setTask] = useState(null);
  const [error, setError] = useState('');
  const [version, refresh] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    let timer;
    async function poll() {
      try {
        const data = await api('/tasks/' + id, 'GET', null, controller.signal);
        setTask(data);
        setError('');
        if (data.status === 'pending' || data.status === 'running') timer = setTimeout(poll, 1200);
      } catch (e) { if (!controller.signal.aborted) setError(e.message); }
    }
    poll();
    return () => { controller.abort(); clearTimeout(timer); };
  }, [id, version]);
  return <div className="task">
    <p role="status">{task ? labels[task.status] : '正在读取批改状态…'}</p>
    {error && <><p className="error">{error}</p><button onClick={() => refresh(v => v + 1)}>刷新状态</button></>}
    {task?.score != null && <p><strong>得分 {task.score}</strong> · {task.score_source === 'teacher' ? '教师评定' : '自动批改'}<br />{task.feedback}</p>}
    {task?.status === 'failed' && task.score_source !== 'teacher' && <ActionForm button="重试批改" onSubmit={async () => {
      await api('/tasks/' + id + '/retry','POST');
      refresh(v => v + 1);
    }}><p className="error">{task.failure}</p></ActionForm>}
  </div>;
}

function TeacherSubmissions({ assignment }) {
  const [submissions, setSubmissions] = useState(null);
  const [error, setError] = useState('');
  const path = '/assignments/' + assignment.id + '/submissions';
  async function refresh() {
    try { setSubmissions(await api(path)); setError(''); }
    catch (e) { setError(e.message); }
  }
  return <details onToggle={e => { if(e.currentTarget.open) refresh(); }}>
    <summary>查看提交与改分</summary>
    <button className="secondary" onClick={refresh}>刷新提交</button>
    {error && <p className="error">{error}</p>}
    {submissions?.length === 0 && <p>暂无提交。</p>}
    {submissions?.map(s => <div key={s.id} className="task">
      <strong>{s.student}</strong> · {labels[s.status]}
      <p className="content">{s.answer}</p>
      {s.failure && <p className="error">{s.failure}</p>}
      <ActionForm key={[s.id,s.score,s.feedback].join('/')} button="保存教师评分" onSubmit={async data => {
        await api('/submissions/' + s.id + '/grade','PUT',{score:Number(data.score),feedback:data.feedback});
        await refresh();
      }}>
        <label>分数（满分 {assignment.max_score}）<input type="number" name="score" required min={0} max={assignment.max_score} defaultValue={s.score ?? ''} /></label>
        <label>反馈<textarea name="feedback" required maxLength={2000} defaultValue={s.feedback} /></label>
      </ActionForm>
    </div>)}
  </details>;
}

function AssignmentCard({ item, teacher }) {
  const [task, setTask] = useState(item.task_id);
  return <article><div className="eyebrow">{item.topic}</div><h2>{item.title}</h2>
    <p className="subtle">截止 {new Date(item.due_at).toLocaleString()} · 满分 {item.max_score}</p>
    <p className="content">{item.question}</p>
    {teacher ? <TeacherSubmissions assignment={item} /> : task ? <Task id={task} /> :
      Date.parse(item.due_at) <= Date.now() ? <p>已截止</p> :
      <ActionForm button="提交作业" onSubmit={async data => setTask((await api('/assignments/' + item.id + '/submissions','POST',data)).task_id)}>
        <label>我的作答<textarea name="answer" required maxLength={4000} /></label>
      </ActionForm>}
  </article>;
}

function ReviewCard({ item, refresh }) {
  const [explanation, setExplanation] = useState('');
  const path = '/reviews/' + item.submission_id;
  return <article><div className="eyebrow">{item.topic} · {labels[item.status]}</div>
    <h2>{item.title}</h2><p className="content">{item.question}</p>
    <p>原作答：{item.answer}</p><p>得分 {item.score} / {item.max_score} · {item.feedback}</p>
    {item.status !== 'resolved' && <>
      <ActionForm button={item.review_date ? '更新复习日期' : '确认加入清单'} onSubmit={async data => {
        await api(path,'PUT',data); await refresh();
      }}><label>复习日期<input name="review_date" type="date" defaultValue={item.review_date} required /></label></ActionForm>
      <ActionForm button="查看错因提示" onSubmit={async () => {
        const data = await api(path + '/explanation','POST');
        setExplanation(data.explanation);
      }} />
      {explanation && <p role="status" className="content">{explanation}</p>}
      {item.review_date && <ActionForm button="记录再次作答" onSubmit={async (data, form) => {
        await api(path + '/attempts','POST',data); form.reset(); await refresh();
      }}><label>再次作答<textarea name="answer" required maxLength={4000} /></label></ActionForm>}
    </>}
    {item.attempts.length > 0 && <details><summary>历史作答</summary><ol>
      {item.attempts.map(attempt => <li key={attempt.id}>{new Date(attempt.created_at).toLocaleString()} · {attempt.answer}</li>)}
    </ol></details>}
  </article>;
}

function Classroom({user, onLogout}) {
  const teacher = user.role === 'teacher';
  const [tab, setTab] = useState('assignments');
  const [items, setItems] = useState([]);
  const [phase, setPhase] = useState('loading');
  const activeTab = useRef(tab);
  activeTab.current = tab;
  async function refresh(section = tab) {
    try {
      const data = await api('/' + section);
      if (activeTab.current !== section) return;
      setItems(data);
      setPhase('');
    } catch (e) { if (activeTab.current === section) setPhase(e.message); }
  }
  useEffect(() => {
    const controller = new AbortController();
    setPhase('loading');
    api('/' + tab,'GET',null,controller.signal).then(data => {
      setItems(data); setPhase('');
    }).catch(e => { if (!controller.signal.aborted) setPhase(e.message); });
    return () => controller.abort();
  }, [tab]);
  return <><header><div><strong>CampusClaw</strong><span>{user.class_name} · {user.username}</span></div>
    <nav><a href="/">班级材料</a><a href="/assistant.html">智能助手</a><button className="secondary" onClick={onLogout}>退出</button></nav>
  </header><main>
    <p className="eyebrow">{teacher ? '教师工作台' : '学生工作台'}</p>
    <h1>{tab === 'reviews' ? '错题复习' : tab === 'learning-stats' ? '本班薄弱知识点' : tab === 'audit' ? '本班审计' : '班级作业'}</h1>
    <nav className="tabs" aria-label="工作台">
      {[['assignments','作业'], ...(teacher ? [['learning-stats','学情'],['audit','审计']] : [['reviews','错题复习']])].map(([id,label]) =>
        <button key={id} aria-pressed={tab === id} className={tab === id ? '' : 'secondary'} onClick={() => {if (tab!==id) {setPhase('loading'); setTab(id);}}}>{label}</button>)}
    </nav>
    {teacher && tab === 'assignments' && <Publish onPublished={() => refresh('assignments')} />}
    {phase && <p role="status">{phase === 'loading' ? '正在读取…' : phase}</p>}
    {!phase && items.length === 0 && <p className="subtle">暂无记录。</p>}
    {!phase && <section className="cards">
      {tab === 'assignments' && items.map(item => <AssignmentCard key={item.id} item={item} teacher={teacher} />)}
      {tab === 'reviews' && items.map(item => <ReviewCard key={item.submission_id} item={item} refresh={() => refresh('reviews')} />)}
      {tab === 'learning-stats' && items.map(item => <article key={item.topic}><h2>{item.topic}</h2><p>{item.count} 道当前错题</p></article>)}
      {tab === 'audit' && items.map((item,i) => <article key={i}><h2>{item.action} · {item.status}</h2><p>
        {new Date(item.created_at).toLocaleString()} · 操作人 {item.actor_id} · 对象 {item.target}<br />
        {item.skill} · 用量 {item.units} · 耗时 {item.elapsed_ms} ms
      </p></article>)}
    </section>}
  </main></>;
}

function App() {
  const [user, setUser] = useState(undefined);
  const [bootstrapError, setBootstrapError] = useState('');
  useEffect(() => {
    const expire = () => setUser(null);
    window.addEventListener('session-expired', expire);
    if (sessionStorage.getItem(tokenKey)) api('/me').then(setUser).catch(e => {
      if (sessionStorage.getItem(tokenKey)) setBootstrapError(e.message);
    });
    else expire();
    return () => window.removeEventListener('session-expired', expire);
  }, []);
  async function logout() {
    try { await api('/logout','POST'); }
    finally { sessionStorage.removeItem(tokenKey); setUser(null); }
  }
  if (bootstrapError) return <main><p role="alert">{bootstrapError}</p><button onClick={() => location.reload()}>重新连接</button></main>;
  if (user === undefined) return <main role="status">正在读取登录状态…</main>;
  return user ? <Classroom user={user} onLogout={logout} /> : <SignIn onLogin={setUser} />;
}

createRoot(document.getElementById('app')).render(<App />);
